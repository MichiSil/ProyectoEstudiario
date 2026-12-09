package broker

import (
	"context"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// El procesamiento de un mensaje continúa la traza que trae en traceparent.
func TestStartConsumeSigueLaTrazaDelMensaje(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	d := amqp.Delivery{
		Headers:   amqp.Table{"traceparent": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"},
		MessageId: "evento-1",
	}
	ctx, span := startConsume(context.Background(), d, "cola-de-prueba")
	defer span.End()

	if got := trace.SpanContextFromContext(ctx).TraceID().String(); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("traceId = %s; tenía que seguir la traza del mensaje", got)
	}

	// Sin encabezados, empieza sin padre y no falla.
	_, sinPadre := startConsume(context.Background(), amqp.Delivery{MessageId: "evento-2"}, "cola-de-prueba")
	sinPadre.End()
}
