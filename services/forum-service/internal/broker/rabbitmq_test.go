package broker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	amqp "github.com/rabbitmq/amqp091-go"
)

// Mientras Solr no responde, el consumo queda en pausa (la métrica en 1) y se
// sigue probando; cuando vuelve, se retoma (la métrica en 0).
func TestPausaHastaQueSolrVuelva(t *testing.T) {
	calls := 0
	c := &Consumer{
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Queue:     SearchIndexQueue,
		ReadyWait: 10 * time.Millisecond,
		Ready: func(context.Context) error {
			calls++
			if calls > 1 && testutil.ToFloat64(paused) != 1 {
				t.Error("la métrica de pausa no está en 1 mientras Solr no responde")
			}
			if calls < 4 {
				return errors.New("Solr no responde")
			}
			return nil
		},
	}
	if !c.waitReady(context.Background()) {
		t.Fatal("waitReady devolvió false sin cancelar el contexto")
	}
	if calls != 4 {
		t.Errorf("Ready se probó %d veces, se esperaban 4", calls)
	}
	if testutil.ToFloat64(paused) != 0 {
		t.Error("con Solr de vuelta la métrica de pausa tiene que quedar en 0")
	}
}

func TestPausaSeCortaAlCancelar(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	c := &Consumer{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ReadyWait: 5 * time.Millisecond,
		Ready: func(context.Context) error { return errors.New("Solr no responde") }}
	if c.waitReady(ctx) {
		t.Fatal("waitReady tiene que devolver false al cancelar el contexto")
	}
}

func TestRetryCountDeCualquierTipoEntero(t *testing.T) {
	for _, v := range []any{int32(3), int64(3), int(3), uint8(3), "3"} {
		if got := retryCount(amqp.Table{HeaderRetryCount: v}); got != 3 {
			t.Errorf("x-retry-count %T(%v) = %d, se esperaba 3", v, v, got)
		}
	}
	if got := retryCount(amqp.Table{}); got != 0 {
		t.Errorf("sin encabezado = %d, se esperaba 0", got)
	}
}
