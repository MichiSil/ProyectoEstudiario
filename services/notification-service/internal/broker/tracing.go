package broker

import (
	"context"
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/MichiSil/ProyectoEstudiario/services/notification-service/internal/consumer"
)

// headerCarrier adapta los encabezados del mensaje al propagador de
// OpenTelemetry: el relay de forum-service manda ahí el traceparent del
// pedido que generó el evento (ADR-011, actualización del 2026-12-09).
type headerCarrier amqp.Table

func (c headerCarrier) Get(key string) string {
	if v, ok := c[key]; ok {
		return fmt.Sprint(v)
	}
	return ""
}

func (c headerCarrier) Set(key, value string) { c[key] = value }

func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

// startConsume abre el span del procesamiento de un mensaje como hijo de la
// traza que trae en sus encabezados. Si no trae ninguna, empieza una nueva.
func startConsume(ctx context.Context, d amqp.Delivery, queue string) (context.Context, trace.Span) {
	if d.Headers != nil {
		ctx = otel.GetTextMapPropagator().Extract(ctx, headerCarrier(d.Headers))
	}
	return otel.Tracer("notification-service/rabbitmq").Start(ctx, "rabbitmq.consume "+queue,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.destination.name", queue),
			attribute.String("messaging.message.id", d.MessageId),
			attribute.String("messaging.message.type", d.Type),
			attribute.String("correlation.id", d.CorrelationId),
		))
}

// endConsume deja en el span qué se hizo con el mensaje.
func endConsume(span trace.Span, decision consumer.Decision, err error) {
	action := "ack"
	switch decision.Action {
	case consumer.Retry:
		action = "reintento"
	case consumer.DeadLetter:
		action = "dlq"
		span.SetStatus(codes.Error, decision.Reason)
	}
	span.SetAttributes(attribute.String("messaging.result", action))
	if decision.Reason != "" {
		span.SetAttributes(attribute.String("messaging.reason", decision.Reason))
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}
