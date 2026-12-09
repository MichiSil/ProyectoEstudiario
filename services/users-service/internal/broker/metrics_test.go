package broker

import (
	"errors"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/MichiSil/ProyectoEstudiario/services/users-service/internal/consumer"
)

// Las seis series existen desde el arranque, en 0 (este test corre primero,
// antes de que los demás sumen).
func TestMetricaArrancaConTodasLasSeries(t *testing.T) {
	const want = `
# HELP users_messages_total Mensajes consumidos por users-service, por cola (benefits, external-authors) y resultado: procesado, reintento o dlq (ADR-005).
# TYPE users_messages_total counter
users_messages_total{queue="benefits",result="dlq"} 0
users_messages_total{queue="benefits",result="procesado"} 0
users_messages_total{queue="benefits",result="reintento"} 0
users_messages_total{queue="external-authors",result="dlq"} 0
users_messages_total{queue="external-authors",result="procesado"} 0
users_messages_total{queue="external-authors",result="reintento"} 0
`
	if err := testutil.CollectAndCompare(messages, strings.NewReader(want)); err != nil {
		t.Error(err)
	}
}

// Cada decisión suma 1 en la serie de su cola y su resultado, y en ninguna otra.
func TestCadaDecisionSumaEnSuSerie(t *testing.T) {
	for _, c := range []struct {
		queue  string
		action consumer.Action
		want   [2]string // queue, result
	}{
		{BenefitsQueue, consumer.Ack, [2]string{"benefits", ResultProcessed}},
		{BenefitsQueue, consumer.Retry, [2]string{"benefits", ResultRetry}},
		{BenefitsQueue, consumer.DeadLetter, [2]string{"benefits", ResultDLQ}},
		{ExternalAuthorsQueue, consumer.Ack, [2]string{"external-authors", ResultProcessed}},
		{ExternalAuthorsQueue, consumer.Retry, [2]string{"external-authors", ResultRetry}},
		{ExternalAuthorsQueue, consumer.DeadLetter, [2]string{"external-authors", ResultDLQ}},
	} {
		before := snapshot()
		countMessage(c.queue, c.action, nil)
		after := snapshot()
		for k, v := range after {
			want := before[k]
			if k == c.want {
				want++
			}
			if v != want {
				t.Errorf("%s con acción %v: la serie %v quedó en %v, se esperaba %v", c.queue, c.action, k, v, want)
			}
		}
	}
}

// Si no se pudo dejar la copia, el mensaje vuelve a la cola y no se cuenta.
func TestSiNoSePudoReencolarNoSeCuenta(t *testing.T) {
	before := snapshot()
	countMessage(BenefitsQueue, consumer.DeadLetter, errors.New("canal cerrado"))
	for k, v := range snapshot() {
		if v != before[k] {
			t.Errorf("la serie %v cambió de %v a %v", k, before[k], v)
		}
	}
}

func snapshot() map[[2]string]float64 {
	m := map[[2]string]float64{}
	for _, q := range []string{"benefits", "external-authors"} {
		for _, r := range []string{ResultProcessed, ResultRetry, ResultDLQ} {
			m[[2]string{q, r}] = testutil.ToFloat64(messages.WithLabelValues(q, r))
		}
	}
	return m
}
