// Package tracing lleva la traza de OpenTelemetry a través de RabbitMQ
// (ADR-011, actualización del 2026-12-09).
//
// El evento se publica después de la moderación, desde el relay del outbox,
// en otro momento y a veces desde otra instancia: la traza del pedido ya
// terminó. Por eso el traceparent se guarda en el evento del outbox al
// moderar, y el relay lo usa para continuar esa traza y mandarlo como
// encabezado del mensaje. Los consumidores lo leen del encabezado.
package tracing

import (
	"context"
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// Header es el encabezado W3C Trace Context, en HTTP y en los mensajes.
const Header = "traceparent"

// TraceParent devuelve el traceparent de la traza activa en ctx, o "" si no
// hay ninguna (por ejemplo, sin Jaeger configurado).
func TraceParent(ctx context.Context) string {
	c := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, c)
	return c[Header]
}

// WithTraceParent continúa la traza de un traceparent guardado.
func WithTraceParent(ctx context.Context, traceparent string) context.Context {
	if traceparent == "" {
		return ctx
	}
	return otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier{Header: traceparent})
}

// Carrier adapta los encabezados de un mensaje de RabbitMQ al propagador.
type Carrier amqp.Table

func (c Carrier) Get(key string) string {
	if v, ok := c[key]; ok {
		return fmt.Sprint(v)
	}
	return ""
}

func (c Carrier) Set(key, value string) { c[key] = value }

func (c Carrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

// Inject agrega la traza activa a los encabezados del mensaje.
func Inject(ctx context.Context, headers amqp.Table) {
	otel.GetTextMapPropagator().Inject(ctx, Carrier(headers))
}

// Extract continúa la traza que trae el mensaje.
func Extract(ctx context.Context, headers amqp.Table) context.Context {
	if headers == nil {
		return ctx
	}
	return otel.GetTextMapPropagator().Extract(ctx, Carrier(headers))
}
