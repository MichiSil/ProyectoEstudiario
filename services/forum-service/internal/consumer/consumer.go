// Package consumer decide qué hacer con cada evento de la cola
// forum.search-indexer: indexarlo, reintentarlo más tarde o mandarlo a la DLQ
// (ADR-005, 3.5; ADR-006, actualización del 2026-12-07). No sabe nada de
// RabbitMQ: recibe el mensaje y devuelve una decisión, que aplica el paquete
// broker, igual que en notification-service y users-service.
package consumer

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"time"
)

// RetryDelays son las esperas entre reintentos del indexador ante un error
// transitorio (ADR-005, 3.5): 1 s, 2 s, 4 s, 8 s y 16 s, más cortas que las
// de las notificaciones para respetar el minuto de RN-26. Agotados, el
// mensaje va a forum.search-indexer.dlq y lo corrige la reconciliación.
var RetryDelays = []time.Duration{
	1 * time.Second,
	2 * time.Second,
	4 * time.Second,
	8 * time.Second,
	16 * time.Second,
}

// Version es la única versión del sobre que se entiende (ADR-005, 3.2).
const Version = 1

// ErrPermanent marca un error que no se arregla reintentando: el mensaje va
// directo a la DLQ.
var ErrPermanent = errors.New("error permanente")

func permanent(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrPermanent, fmt.Sprintf(format, a...))
}

// Message es un mensaje recibido de la cola.
type Message struct {
	Body      []byte
	MessageID string
	Retries   int // encabezado x-retry-count
}

// Action es lo que el broker tiene que hacer con el mensaje.
type Action int

const (
	Ack        Action = iota // procesado (o descartado): se confirma
	Retry                    // a la cola de reintentos, que lo devuelve después de Delay
	DeadLetter               // a la DLQ, con Reason
)

// Decision es el resultado de procesar un mensaje.
type Decision struct {
	Action Action
	Delay  time.Duration
	Reason string
	// Pause pide al broker que deje de tomar mensajes hasta que Solr vuelva a
	// responder: si Solr está caído, los demás mensajes fallarían igual y
	// gastarían sus reintentos. Mientras tanto esperan en la cola.
	Pause bool
}

// Event es el sobre común de los eventos (ADR-005, 3.2).
type Event struct {
	EventID       string          `json:"eventId"`
	EventType     string          `json:"eventType"`
	EventVersion  int             `json:"eventVersion"`
	OccurredAt    time.Time       `json:"occurredAt"`
	CorrelationID string          `json:"correlationId"`
	Data          json.RawMessage `json:"data"`
}

// parse lee el sobre y valida que sea de uno de los tipos esperados. Todos
// sus errores son permanentes: un mensaje mal formado no se arregla
// reintentando.
func parse(body []byte, types []string, data any) (Event, error) {
	var e Event
	if err := json.Unmarshal(body, &e); err != nil {
		return e, permanent("JSON inválido: %v", err)
	}
	known := false
	for _, t := range types {
		known = known || e.EventType == t
	}
	switch {
	case strings.TrimSpace(e.EventID) == "":
		return e, permanent("falta eventId")
	case !known:
		return e, permanent("eventType inesperado: %q", e.EventType)
	case e.EventVersion != Version:
		return e, permanent("eventVersion desconocida: %d", e.EventVersion)
	}
	if err := json.Unmarshal(e.Data, data); err != nil {
		return e, permanent("data inválida: %v", err)
	}
	return e, nil
}

// retryPolicy arma la decisión ante un error: DLQ si es permanente o se
// agotaron los reintentos, Retry con la espera que corresponde si no.
type retryPolicy struct {
	Delays []time.Duration
	Jitter func() float64
}

func (p retryPolicy) decide(log *slog.Logger, err error, retries int) Decision {
	delays := p.Delays
	if delays == nil {
		delays = RetryDelays
	}
	if errors.Is(err, ErrPermanent) {
		log.Error("evento descartado a la DLQ", "reason", err.Error())
		return Decision{Action: DeadLetter, Reason: err.Error()}
	}
	if retries >= len(delays) {
		log.Error("se agotaron los reintentos, el evento va a la DLQ", "reason", err.Error())
		return Decision{Action: DeadLetter, Reason: "reintentos agotados: " + err.Error()}
	}
	jitter := rand.Float64
	if p.Jitter != nil {
		jitter = p.Jitter
	}
	d := delays[retries]
	d += time.Duration(float64(d) * 0.2 * (jitter()*2 - 1)) // ±20 %
	log.Warn("error transitorio, el evento se reintenta", "delayMs", d.Milliseconds(), "reason", err.Error())
	return Decision{Action: Retry, Delay: d, Reason: err.Error()}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
