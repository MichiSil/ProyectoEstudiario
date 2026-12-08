package ai

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/MichiSil/ProyectoEstudiario/services/planner-service/internal/adapters/rules"
)

// conTrazas instala, mientras dura el test, un proveedor de trazas que guarda
// los spans en memoria y el propagador W3C, como hace main con Jaeger.
func conTrazas(t *testing.T) (*tracetest.InMemoryExporter, trace.Tracer) {
	t.Helper()
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
		_ = tp.Shutdown(context.Background())
	})
	return exp, tp.Tracer("test")
}

func atributo(s sdktrace.ReadOnlySpan, key attribute.Key) (string, bool) {
	for _, kv := range s.Attributes() {
		if kv.Key == key {
			return kv.Value.Emit(), true
		}
	}
	return "", false
}

// Con un span activo, el pedido a la IA lleva traceparent con la misma traza
// y su span es hijo del pedido de propuesta, con el modelo y sin la API key.
func TestClient_PropagaLaTraza(t *testing.T) {
	exp, tracer := conTrazas(t)
	var traceparent string
	c, _ := fakeGroq(t, func(w http.ResponseWriter, r *http.Request) {
		traceparent = r.Header.Get("traceparent")
		reply(validPlan)(w, r)
	})

	ctx, parent := tracer.Start(context.Background(), "POST /api/planner/plans/propose")
	if _, err := c.Generate(ctx, input()); err != nil {
		t.Fatal(err)
	}
	parent.End()

	traceID := parent.SpanContext().TraceID().String()
	if !strings.Contains(traceparent, traceID) {
		t.Fatalf("traceparent = %q, se esperaba la traza %s", traceparent, traceID)
	}

	var ia sdktrace.ReadOnlySpan
	for _, s := range exp.GetSpans().Snapshots() {
		if strings.HasPrefix(s.Name(), "ia ") {
			ia = s
		}
	}
	if ia == nil {
		t.Fatalf("no hay span de la llamada a la IA: %v", exp.GetSpans())
	}
	if ia.Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Error("el span de la IA no es hijo del pedido de propuesta")
	}
	if ia.SpanKind() != trace.SpanKindClient {
		t.Errorf("tipo de span = %v, se esperaba client", ia.SpanKind())
	}
	if m, _ := atributo(ia, "ia.model"); m != "modelo-de-prueba" {
		t.Errorf("ia.model = %q", m)
	}
	for _, kv := range ia.Attributes() {
		if strings.Contains(kv.Value.Emit(), "clave-de-prueba") {
			t.Errorf("el span tiene la API key en %s", kv.Key)
		}
	}
}

// Sin span activo el pedido sale igual: la traza es opcional.
func TestClient_SinTrazaActiva(t *testing.T) {
	conTrazas(t)
	c, _ := fakeGroq(t, reply(validPlan))
	if _, err := c.Generate(context.Background(), input()); err != nil {
		t.Fatal(err)
	}
}

// Si la IA falla, su span queda con error y el span del pedido dice que el
// plan lo armó el motor de reglas, y por qué.
func TestFallback_AnotaElResultadoEnLaTraza(t *testing.T) {
	exp, tracer := conTrazas(t)
	c, _ := fakeGroq(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "caído", http.StatusServiceUnavailable)
	})
	gen := WithFallback(c, rules.Engine{}, nil)

	ctx, parent := tracer.Start(context.Background(), "propuesta")
	p, err := gen.Generate(ctx, input())
	parent.End()
	if err != nil || p.GeneratedBy != "reglas" {
		t.Fatalf("Generate = %+v, %v; se esperaba el plan por reglas", p, err)
	}

	var iaConError bool
	for _, s := range exp.GetSpans().Snapshots() {
		switch {
		case strings.HasPrefix(s.Name(), "ia "):
			iaConError = iaConError || s.Status().Code == codes.Error
		case s.Name() == "propuesta":
			if v, _ := atributo(s, "plan.generado_por"); v != "reglas" {
				t.Errorf("plan.generado_por = %q", v)
			}
			if v, _ := atributo(s, "ia.motivo_falla"); v != "http_status" {
				t.Errorf("ia.motivo_falla = %q", v)
			}
		}
	}
	if !iaConError {
		t.Error("ningún span de la IA quedó con error")
	}
}
