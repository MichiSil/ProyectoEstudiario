package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MichiSil/ProyectoEstudiario/services/notification-service/internal/consumer"
	"github.com/MichiSil/ProyectoEstudiario/services/notification-service/internal/event"
)

// authServer es un servidor SMTP falso como el de un proveedor real: ofrece
// STARTTLS (si withTLS) y AUTH PLAIN, y sólo acepta user/pass.
type authServer struct {
	addr     string
	pool     *x509.CertPool
	received chan string
	// authOverTLS dice, en cada AUTH, si la conexión ya estaba cifrada.
	authOverTLS chan bool
}

func newAuthServer(t *testing.T, withTLS bool, user, pass string) *authServer {
	t.Helper()
	// El certificado de prueba de httptest vale para 127.0.0.1.
	tlsSrv := httptest.NewUnstartedServer(nil)
	tlsSrv.StartTLS()
	cert := tlsSrv.TLS.Certificates[0]
	pool := x509.NewCertPool()
	pool.AddCert(tlsSrv.Certificate())
	tlsSrv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &authServer{addr: ln.Addr().String(), pool: pool, received: make(chan string, 1), authOverTLS: make(chan bool, 1)}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var c net.Conn = conn
		r := bufio.NewReader(c)
		say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
		encrypted, authed := false, false
		say("220 proveedor ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			raw := strings.TrimSpace(line)
			cmd := strings.ToUpper(raw)
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				if withTLS && !encrypted {
					say("250-proveedor")
					say("250-STARTTLS")
					say("250 AUTH PLAIN")
				} else {
					say("250-proveedor")
					say("250 AUTH PLAIN")
				}
			case cmd == "STARTTLS":
				say("220 dale")
				tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
				if err := tc.Handshake(); err != nil {
					return
				}
				c, r, encrypted = tc, bufio.NewReader(tc), true
			case strings.HasPrefix(cmd, "AUTH PLAIN"):
				s.authOverTLS <- encrypted
				parts := strings.Fields(raw)
				got, _ := base64.StdEncoding.DecodeString(parts[len(parts)-1])
				if string(got) != "\x00"+user+"\x00"+pass {
					say("535 5.7.8 credenciales inválidas")
					continue
				}
				authed = true
				say("235 2.7.0 ok")
			case strings.HasPrefix(cmd, "MAIL FROM"):
				if !authed {
					say("530 5.7.0 se necesita autenticación")
					continue
				}
				say("250 ok")
			case strings.HasPrefix(cmd, "RCPT TO"):
				say("250 ok")
			case cmd == "DATA":
				say("354 dale")
				var msg strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if l == ".\r\n" {
						break
					}
					msg.WriteString(l)
				}
				s.received <- msg.String()
				say("250 encolado")
			case cmd == "QUIT":
				say("221 chau")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return s
}

func mailDePrueba() consumer.Mail {
	return consumer.Mail{MessageID: "ev-login", To: "ana@example.com", ToName: "Ana", Subject: "Prueba", Body: "hola\n"}
}

func (s *authServer) smtp(user, pass string) *SMTP {
	return &SMTP{Addr: s.addr, From: "Estudiario <no-reply@estudiario.test>", Username: user, Password: pass,
		TLSConfig: &tls.Config{RootCAs: s.pool, ServerName: "127.0.0.1"}}
}

func sendWith(t *testing.T, m *SMTP) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return m.Send(ctx, mailDePrueba())
}

// Con usuario: cifra con STARTTLS, se autentica y manda (proveedor real).
func TestLoginConStartTLS(t *testing.T) {
	srv := newAuthServer(t, true, "estudiario@gmail.com", "clave-de-aplicacion")
	if err := sendWith(t, srv.smtp("estudiario@gmail.com", "clave-de-aplicacion")); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !<-srv.authOverTLS {
		t.Fatal("la contraseña se mandó sin cifrar")
	}
	if msg := <-srv.received; !strings.Contains(msg, "hola") {
		t.Fatalf("mensaje = %q", msg)
	}
}

// Una contraseña rechazada es un problema de configuración, no del mail: es
// transitorio (se reintenta) y el error dice qué variable revisar.
func TestLoginRechazadoEsTransitorio(t *testing.T) {
	srv := newAuthServer(t, true, "estudiario@gmail.com", "clave-de-aplicacion")
	err := sendWith(t, srv.smtp("estudiario@gmail.com", "otra-clave"))
	if err == nil {
		t.Fatal("se esperaba un error con la contraseña incorrecta")
	}
	if errors.Is(err, event.ErrPermanent) {
		t.Fatalf("un login rechazado no tiene que ser permanente: %v", err)
	}
	if !strings.Contains(err.Error(), "SMTP_PASSWORD") {
		t.Errorf("el error tiene que decir qué revisar: %v", err)
	}
}

// Sin usuario no se intenta el login aunque el servidor lo ofrezca (Mailpit).
func TestSinUsuarioNoHaceLogin(t *testing.T) {
	srv := newAuthServer(t, true, "x", "y")
	err := sendWith(t, srv.smtp("", ""))
	select {
	case <-srv.authOverTLS:
		t.Fatal("sin usuario no tiene que mandar AUTH")
	default:
	}
	// Este servidor exige login: sin usuario, MAIL FROM se rechaza.
	if err == nil {
		t.Fatal("el servidor exige login y el mail salió igual")
	}
}

// Un servidor remoto sin STARTTLS: no se manda la contraseña. A uno local
// (tests) sí, porque no sale de la máquina.
func TestSinStartTLSNoMandaLaContraseña(t *testing.T) {
	if isLocalhost("smtp.gmail.com") || !isLocalhost("127.0.0.1") || !isLocalhost("localhost") {
		t.Fatal("isLocalhost clasifica mal")
	}
	srv := newAuthServer(t, false, "u", "p")
	if err := sendWith(t, srv.smtp("u", "p")); err != nil {
		t.Fatalf("a un servidor local sin STARTTLS tiene que poder mandar: %v", err)
	}
	if <-srv.authOverTLS {
		t.Fatal("este servidor no tiene TLS")
	}
}
