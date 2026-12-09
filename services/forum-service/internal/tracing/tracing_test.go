package tracing

import (
	"context"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const parent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

// El traceparent guardado en el outbox viaja en los encabezados del mensaje y
// el consumidor continúa la misma traza.
func TestLaTrazaViajaPorElMensaje(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})

	ctx := WithTraceParent(context.Background(), parent)
	if got := TraceParent(ctx); got != parent {
		t.Fatalf("TraceParent = %q, se esperaba %q", got, parent)
	}

	headers := amqp.Table{}
	Inject(ctx, headers)
	if headers[Header] != parent {
		t.Fatalf("encabezados = %v", headers)
	}

	got := trace.SpanContextFromContext(Extract(context.Background(), headers))
	if got.TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("el consumidor no siguió la traza: %v", got.TraceID())
	}
}

func TestSinTrazaNoHaceNada(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	if got := TraceParent(context.Background()); got != "" {
		t.Fatalf("sin traza activa TraceParent tiene que ser vacío: %q", got)
	}
	if ctx := Extract(context.Background(), nil); trace.SpanContextFromContext(ctx).IsValid() {
		t.Fatal("sin encabezados no tiene que inventar una traza")
	}
}
