// Package broker consume la cola forum.search-indexer y aplica la decisión
// del consumidor, igual que users-service y notification-service (ADR-005,
// 3.1 y 3.5):
//
//   - Ack: confirma el mensaje.
//   - Retry: lo publica en forum.search-indexer.retry con un TTL igual a la
//     espera y el encabezado x-retry-count; al vencer, RabbitMQ lo devuelve a
//     la cola principal. Mientras tanto, los demás mensajes siguen.
//   - DeadLetter: lo publica en forum.search-indexer.dlq con el motivo.
//
// En los dos últimos casos el original se confirma recién cuando el broker
// confirmó la copia, así un mensaje nunca se pierde. La topología la crea
// rabbitmq-init: el usuario de forum-service no puede declarar colas.
//
// Además, si la decisión pide pausa (Solr no responde), deja de consumir: los
// mensajes que ya tenía vuelven a la cola sin contar como reintento, y no
// toma más hasta que Ready diga que Solr volvió. Así un Solr caído por varios
// minutos no manda todo a la DLQ: los cambios esperan en RabbitMQ y se
// indexan apenas vuelve (ADR-006, actualización del 2026-12-07).
package broker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/consumer"
)

// Cola del indexador (ADR-005, 3.1; la crea deploy/rabbitmq/init-broker.sh).
const (
	SearchIndexQueue      = "forum.search-indexer"
	SearchIndexRetryQueue = "forum.search-indexer.retry"
	SearchIndexDLQ        = "forum.search-indexer.dlq"
)

// Encabezados de los mensajes reintentados o fallidos.
const (
	HeaderRetryCount = "x-retry-count"
	HeaderReason     = "x-failure-reason"
)

// Prefetch es cuántos mensajes sin confirmar recibe a la vez (ADR-005, 3.1).
const Prefetch = 10

// MaxReadyWait es lo máximo que se espera entre dos pruebas de Ready mientras
// el consumo está en pausa: cuando Solr vuelve, el consumo se retoma en, como
// mucho, este tiempo.
const MaxReadyWait = 5 * time.Second

const publishTimeout = 5 * time.Second

var paused = promauto.NewGauge(prometheus.GaugeOpts{
	Name: "forum_search_indexer_paused",
	Help: "1 si el indexador no consume forum.search-indexer porque Solr no responde (los eventos esperan en la cola); 0 si consume.",
})

// errPaused corta el consumo cuando una decisión pide pausa.
var errPaused = errors.New("consumo en pausa: Solr no responde")

// Handler procesa un mensaje y decide qué hacer con él.
type Handler interface {
	Handle(ctx context.Context, msg consumer.Message) consumer.Decision
}

// Consumer consume una cola y se reconecta con espera exponencial (1 s, 2 s,
// 4 s…, hasta 30 s) si RabbitMQ se cae o todavía no arrancó.
type Consumer struct {
	URL                    string
	Handler                Handler
	Logger                 *slog.Logger
	Queue, RetryQueue, DLQ string
	// Ready, si no es nil, se consulta antes de consumir y después de una
	// pausa: mientras devuelva error, no se toman mensajes.
	Ready func(ctx context.Context) error
	// ReadyWait reemplaza a MaxReadyWait (los tests usan esperas cortas).
	ReadyWait time.Duration
}

// Run consume hasta que se cancele ctx.
func (c *Consumer) Run(ctx context.Context) {
	wait := time.Second
	for {
		if !c.waitReady(ctx) {
			return
		}
		started := time.Now()
		err := c.consume(ctx)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errPaused) {
			continue // waitReady espera a que Solr vuelva
		}
		if time.Since(started) > time.Minute {
			wait = time.Second // estuvo andando: la caída es nueva
		}
		c.Logger.Warn("RabbitMQ no disponible, reintentando", "queue", c.Queue, "waitMs", wait.Milliseconds(), "error", errString(err))
		if !sleep(ctx, wait) {
			return
		}
		wait = min(wait*2, 30*time.Second)
	}
}

// waitReady espera a que Ready no devuelva error, probando con espera
// exponencial hasta ReadyWait. Devuelve false si se canceló ctx.
func (c *Consumer) waitReady(ctx context.Context) bool {
	if c.Ready == nil {
		return true
	}
	maxWait := c.ReadyWait
	if maxWait <= 0 {
		maxWait = MaxReadyWait
	}
	wait, since := min(time.Second, maxWait), time.Time{}
	for {
		err := c.Ready(ctx)
		if err == nil {
			paused.Set(0)
			if !since.IsZero() {
				c.Logger.Info("Solr volvió: se retoma el consumo de la cola", "queue", c.Queue, "pausedMs", time.Since(since).Milliseconds())
			}
			return true
		}
		if since.IsZero() {
			since = time.Now()
			paused.Set(1)
			c.Logger.Warn("Solr no responde: el consumo de la cola queda en pausa y los eventos esperan en RabbitMQ",
				"queue", c.Queue, "error", err.Error())
		}
		if !sleep(ctx, wait) {
			return false
		}
		wait = min(wait*2, maxWait)
	}
}

// consume abre la conexión y procesa mensajes hasta que se corte, se cancele
// ctx o una decisión pida pausa.
func (c *Consumer) consume(ctx context.Context) error {
	conn, err := amqp.DialConfig(c.URL, amqp.Config{
		Dial:       amqp.DefaultDial(5 * time.Second),
		Properties: amqp.Table{"connection_name": "forum-service " + c.Queue},
	})
	if err != nil {
		return fmt.Errorf("conectar: %w", err)
	}
	// Al cerrar la conexión, los mensajes sin confirmar vuelven a la cola.
	defer conn.Close()

	in, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("abrir canal: %w", err)
	}
	if err := in.Qos(Prefetch, 0, false); err != nil {
		return fmt.Errorf("prefetch: %w", err)
	}
	// Canal aparte, en modo confirmación, para los reintentos y la DLQ.
	out, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("abrir canal: %w", err)
	}
	if err := out.Confirm(false); err != nil {
		return fmt.Errorf("activar confirmaciones: %w", err)
	}
	// Cancelar consumeCtx deja de recibir mensajes (basic.cancel).
	consumeCtx, stop := context.WithCancel(ctx)
	defer stop()
	deliveries, err := in.ConsumeWithContext(consumeCtx, c.Queue, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consumir %s: %w", c.Queue, err)
	}
	c.Logger.Info("consumiendo eventos", "queue", c.Queue, "prefetch", Prefetch)

	var pause atomic.Bool
	var wg sync.WaitGroup
	for range Prefetch {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for d := range deliveries {
				if pause.Load() {
					// Ya se decidió pausar: vuelve a la cola sin contar como intento.
					_ = d.Nack(false, true)
					continue
				}
				if c.process(ctx, out, d) {
					pause.Store(true)
					stop()
				}
				if out.IsClosed() {
					// Sin canal para reintentos y DLQ no se puede seguir:
					// se corta la conexión y Run se reconecta.
					_ = conn.Close()
				}
			}
		}()
	}
	// deliveries se cierra al cancelar consumeCtx o cuando se corta la conexión o el canal.
	closed := conn.NotifyClose(make(chan *amqp.Error, 1))
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if pause.Load() {
		return errPaused
	}
	select {
	case err := <-closed:
		if err != nil {
			return err
		}
	default:
	}
	return errors.New("se cortó el consumo de la cola")
}

// process aplica la decisión del Handler y devuelve si pidió pausa.
func (c *Consumer) process(ctx context.Context, out *amqp.Channel, d amqp.Delivery) (pause bool) {
	// El procesamiento sigue la traza del pedido que generó el evento
	// (traceparent en los encabezados, ADR-011).
	ctx, span := startConsume(ctx, d, c.Queue)
	retries := retryCount(d.Headers)
	decision := c.Handler.Handle(ctx, consumer.Message{Body: d.Body, MessageID: d.MessageId, Retries: retries})

	var err error
	defer func() { endConsume(span, decision, err) }()
	switch decision.Action {
	case consumer.Retry:
		err = c.forward(ctx, out, d, c.RetryQueue, retries+1, decision)
	case consumer.DeadLetter:
		err = c.forward(ctx, out, d, c.DLQ, retries, decision)
	}
	if err != nil {
		// No se pudo dejar la copia: el original vuelve a la cola y se procesa
		// de nuevo (indexar dos veces deja el índice igual).
		c.Logger.Error("no se pudo reencolar el mensaje, vuelve a la cola", "messageId", d.MessageId, "error", err.Error())
		_ = d.Nack(false, true)
		return decision.Pause
	}
	if err := d.Ack(false); err != nil {
		c.Logger.Error("no se pudo confirmar el mensaje", "messageId", d.MessageId, "error", err.Error())
	}
	return decision.Pause
}

// forward publica una copia del mensaje en otra cola, por el exchange por
// defecto, y espera la confirmación del broker.
func (c *Consumer) forward(ctx context.Context, out *amqp.Channel, d amqp.Delivery, queue string, retries int, decision consumer.Decision) error {
	headers := amqp.Table{}
	for k, v := range d.Headers {
		headers[k] = v
	}
	headers[HeaderRetryCount] = int32(retries)
	headers[HeaderReason] = decision.Reason
	msg := amqp.Publishing{
		Headers:       headers,
		ContentType:   d.ContentType,
		DeliveryMode:  amqp.Persistent,
		MessageId:     d.MessageId,
		CorrelationId: d.CorrelationId,
		Type:          d.Type,
		Timestamp:     d.Timestamp,
		AppId:         d.AppId,
		Body:          d.Body,
	}
	if decision.Action == consumer.Retry {
		// TTL por mensaje: cuando vence, la cola de reintentos lo devuelve a la principal.
		msg.Expiration = strconv.FormatInt(max(decision.Delay.Milliseconds(), 1), 10)
	}
	pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishTimeout)
	defer cancel()
	confirm, err := out.PublishWithDeferredConfirmWithContext(pubCtx, "", queue, false, false, msg)
	if err != nil {
		return err
	}
	ok, err := confirm.WaitContext(pubCtx)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("RabbitMQ rechazó el mensaje en %s", queue)
	}
	return nil
}

// retryCount lee x-retry-count, que puede llegar como distintos tipos enteros.
func retryCount(h amqp.Table) int {
	switch v := h[HeaderRetryCount].(type) {
	case int:
		return v
	case int8:
		return int(v)
	case int16:
		return int(v)
	case int32:
		return int(v)
	case int64:
		return int(v)
	case uint8:
		return int(v)
	case uint16:
		return int(v)
	case uint32:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	default:
		return 0
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
