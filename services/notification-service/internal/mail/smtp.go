// Package mail manda los mails por SMTP. En local el servidor es Mailpit, que
// los guarda y los muestra en http://localhost:8025 en lugar de mandarlos.
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/MichiSil/ProyectoEstudiario/services/notification-service/internal/consumer"
	"github.com/MichiSil/ProyectoEstudiario/services/notification-service/internal/event"
)

// SMTP manda mails por SMTP: sin autenticación a Mailpit (local) o, con
// Username, con STARTTLS y login a un proveedor real (la nube). Toda la
// conversación respeta el deadline del contexto (10 s, ADR-005, 3.4).
//
// Errores (ADR-005, 3.5):
//   - el servidor no responde, corta la conexión o responde 4xx: transitorio;
//   - responde 5xx (por ejemplo, la dirección no existe) o la dirección es
//     inválida: permanente (event.ErrPermanent).
type SMTP struct {
	Addr    string // host:puerto
	From    string // por ejemplo "Estudiario <no-reply@estudiario.local>"
	HelloAs string // nombre que se presenta en EHLO; por defecto "notification-service"
	// Username y Password activan el login (AUTH PLAIN) para un proveedor
	// real (Gmail, Brevo). Sin usuario, se manda sin autenticación, como a
	// Mailpit. Con usuario, la conexión se cifra con STARTTLS antes de mandar
	// la contraseña: si el servidor no lo ofrece, no se manda (salvo a un
	// servidor local, para los tests).
	Username string
	Password string
	// TLSConfig es la configuración de STARTTLS; nil verifica el certificado
	// del servidor contra el nombre de Addr.
	TLSConfig *tls.Config
	Now       func() time.Time
	dialer    net.Dialer
}

// Send manda el mail.
func (s *SMTP) Send(ctx context.Context, m consumer.Mail) (err error) {
	// El envío es un span de la traza del mensaje. No lleva la dirección del
	// destinatario: es un dato personal (ADR-011).
	ctx, span := otel.Tracer("notification-service/smtp").Start(ctx, "smtp.send",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("server.address", s.Addr)))
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()

	from, err := s.from()
	if err != nil {
		return err
	}
	to, err := mail.ParseAddress(m.To)
	if err != nil {
		return event.Permanent("dirección de mail inválida %q: %v", m.To, err)
	}
	to.Name = m.ToName

	conn, err := s.dialer.DialContext(ctx, "tcp", s.Addr)
	if err != nil {
		return fmt.Errorf("conectar al servidor de mail: %w", err)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	host, _, _ := net.SplitHostPort(s.Addr)
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return classify("saludo del servidor de mail", err)
	}
	defer c.Close()

	hello := s.HelloAs
	if hello == "" {
		hello = "notification-service"
	}
	if err := c.Hello(hello); err != nil {
		return classify("EHLO", err)
	}
	if err := s.login(c, host); err != nil {
		return err
	}
	if err := c.Mail(from.Address); err != nil {
		return classify("MAIL FROM", err)
	}
	if err := c.Rcpt(to.Address); err != nil {
		return classify("RCPT TO", err)
	}
	w, err := c.Data()
	if err != nil {
		return classify("DATA", err)
	}
	if _, err := w.Write(s.message(from, to, m)); err != nil {
		return classify("enviar el mensaje", err)
	}
	if err := w.Close(); err != nil {
		return classify("fin del mensaje", err)
	}
	_ = c.Quit()
	return nil
}

func (s *SMTP) from() (*mail.Address, error) {
	a, err := mail.ParseAddress(s.From)
	if err != nil {
		return nil, fmt.Errorf("MAIL_FROM inválido %q: %w", s.From, err)
	}
	return a, nil
}

// message arma el mail en texto plano UTF-8. El Message-ID sale del eventId,
// así cada decisión de moderación se reconoce en el servidor de mail.
func (s *SMTP) message(from, to *mail.Address, m consumer.Mail) []byte {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	var b bytes.Buffer
	header := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	header("From", from.String())
	header("To", to.String())
	header("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	header("Date", now().Format(time.RFC1123Z))
	if m.MessageID != "" {
		header("Message-ID", "<"+m.MessageID+"@estudiario.local>")
	}
	header("MIME-Version", "1.0")
	header("Content-Type", `text/plain; charset="utf-8"`)
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write(bytes.ReplaceAll([]byte(m.Body), []byte("\n"), []byte("\r\n")))
	_ = qp.Close()
	return b.Bytes()
}

// classify marca como permanentes las respuestas 5xx del servidor. Las 4xx y
// los errores de red son transitorios.
// login cifra la conexión y se autentica, sólo si hay usuario configurado.
// Un login rechazado no es un error permanente del mail: es la configuración
// (usuario o contraseña de aplicación), así que se reintenta y, si no se
// corrige, termina en la DLQ con el motivo.
func (s *SMTP) login(c *smtp.Client, host string) error {
	if s.Username == "" {
		return nil
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		cfg := s.TLSConfig
		if cfg == nil {
			cfg = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
		}
		if err := c.StartTLS(cfg); err != nil {
			return fmt.Errorf("STARTTLS con el servidor de mail: %w", err)
		}
	} else if !isLocalhost(host) {
		return errors.New("el servidor de mail no ofrece STARTTLS: no se manda la contraseña sin cifrar")
	}
	if ok, _ := c.Extension("AUTH"); !ok {
		return errors.New("el servidor de mail no ofrece AUTH y hay usuario configurado (SMTP_USERNAME)")
	}
	if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); err != nil {
		return fmt.Errorf("el servidor de mail rechazó el usuario o la contraseña (SMTP_USERNAME, SMTP_PASSWORD): %v", err)
	}
	return nil
}

func isLocalhost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func classify(step string, err error) error {
	var tp *textproto.Error
	if errors.As(err, &tp) && tp.Code >= 500 {
		return event.Permanent("%s: el servidor de mail respondió %d %s", step, tp.Code, tp.Msg)
	}
	return fmt.Errorf("%s: %w", step, err)
}
