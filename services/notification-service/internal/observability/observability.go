// Package observability configura las trazas y los logs de
// notification-service (ADR-011, actualización del 2026-12-09).
//
// notification-service no recibe pedidos HTTP de los usuarios: su trabajo
// empieza en un mensaje de RabbitMQ. Cada mensaje abre un span hijo de la
// traza del pedido que lo generó (el traceparent que manda el relay del foro),
// y el envío del mail es otro span adentro. Así, en Jaeger se ve el recorrido
// completo: moderar → publicar → consumir → mandar el mail.
package observability

import (
	"context"
	"log/slog"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// SetupTracing configura OpenTelemetry con el propagador W3C y, si está
// OTEL_EXPORTER_OTLP_ENDPOINT, exporta las trazas por OTLP/HTTP (a Jaeger).
// Sin esa variable el servicio funciona igual, sin exportar.
func SetupTracing(ctx context.Context, service string) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func(context.Context) error { return nil }, nil
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(semconv.ServiceName(service)))
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(res))
	otel.SetTracerProvider(tp)
	return tp.Shutdown, nil
}

// NewLogger crea el logger JSON del servicio, con service e instance fijos.
// Los logs que reciben el contexto de un mensaje llevan además su traceId.
func NewLogger(service, instance string) *slog.Logger {
	return slog.New(traceHandler{slog.NewJSONHandler(os.Stdout, nil)}).
		With("service", service, "instance", instance)
}

// traceHandler agrega a cada log el traceId y el spanId del contexto.
type traceHandler struct{ slog.Handler }

func (h traceHandler) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r.AddAttrs(slog.String("traceId", sc.TraceID().String()), slog.String("spanId", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h traceHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return traceHandler{h.Handler.WithAttrs(a)}
}

func (h traceHandler) WithGroup(n string) slog.Handler {
	return traceHandler{h.Handler.WithGroup(n)}
}
