package broker

import (
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/MichiSil/ProyectoEstudiario/services/users-service/internal/consumer"
)

// Resultados de un mensaje en las métricas (ADR-005, ADR-011).
const (
	ResultProcessed = "procesado" // se procesó o se descartó (duplicado, evento que no aplica)
	ResultRetry     = "reintento" // a la cola .retry
	ResultDLQ       = "dlq"       // a la cola .dlq
)

var messages = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "users_messages_total",
	Help: "Mensajes consumidos por users-service, por cola (benefits, external-authors) y resultado: procesado, reintento o dlq (ADR-005).",
}, []string{"queue", "result"})

// Todas las combinaciones arrancan en 0: así increase() ve el primer mensaje
// que va a la DLQ (sin la serie previa, el primer 1 no cuenta como aumento).
func init() {
	for _, q := range []string{BenefitsQueue, ExternalAuthorsQueue} {
		for _, r := range []string{ResultProcessed, ResultRetry, ResultDLQ} {
			messages.WithLabelValues(queueLabel(q), r)
		}
	}
}

// queueLabel es el nombre corto de la cola en la métrica:
// users.benefits → benefits, users.external-authors → external-authors.
func queueLabel(queue string) string {
	return strings.TrimPrefix(queue, "users.")
}

// countMessage suma el mensaje según la decisión que se aplicó. Si no se pudo
// dejar la copia en la cola de reintentos o en la DLQ (forwardErr), el original
// vuelve a la cola principal sin decisión aplicada y no se cuenta: se va a
// contar cuando se procese de nuevo.
func countMessage(queue string, action consumer.Action, forwardErr error) {
	if forwardErr != nil {
		return
	}
	result := ResultProcessed
	switch action {
	case consumer.Retry:
		result = ResultRetry
	case consumer.DeadLetter:
		result = ResultDLQ
	}
	messages.WithLabelValues(queueLabel(queue), result).Inc()
}
