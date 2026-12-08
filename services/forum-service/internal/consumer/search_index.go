package consumer

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/model"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/search"
)

// Métricas del indexador (ADR-006, ADR-011).
var (
	indexLag = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "forum_search_index_lag_seconds",
		Help: "Retraso del último evento indexado: desde que pasó el cambio (occurredAt) hasta que se mandó a Solr, sin los ≤ 5 s de commitWithin (RN-26).",
	})
	indexEvents = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "forum_search_index_events_total",
		Help: "Eventos de forum.search-indexer procesados, por resultado: indexed, removed, retry o dlq.",
	}, []string{"result"})
)

// Resultados de forum_search_index_events_total.
const (
	ResultIndexed = "indexed"
	ResultRemoved = "removed"
	ResultRetry   = "retry"
	ResultDLQ     = "dlq"
)

// Todos los resultados arrancan en 0: si la serie dlq aparece directamente en
// 1, increase() no lo cuenta como aumento e IndexadorEnLaDLQ no salta (ADR-011).
func init() {
	for _, r := range []string{ResultIndexed, ResultRemoved, ResultRetry, ResultDLQ} {
		indexEvents.WithLabelValues(r)
	}
}

// Indexer pone en Solr el estado actual de un resumen (search.Indexer).
type Indexer interface {
	Index(ctx context.Context, summaryID string) (search.Result, error)
}

// SearchIndex consume la cola forum.search-indexer (summary.approved,
// summary.deleted y summary.rated) y mantiene el índice de Solr al día:
//
//   - El evento es sólo un aviso de qué resumen mirar: el indexador relee el
//     resumen en MongoDB y lo agrega o lo borra según su estado actual. Por eso
//     un evento repetido o fuera de orden deja el índice igual, y no hace falta
//     guardar los eventId procesados (ADR-006, 3).
//   - Si Solr o MongoDB fallan, el mensaje se reintenta con 1, 2, 4, 8 y 16 s
//     de espera; agotados, va a la DLQ y lo corrige la reconciliación.
//   - Si el que falla es Solr, además se pide al broker que pause el consumo
//     hasta que vuelva: los demás mensajes esperan en la cola sin gastar sus
//     reintentos, y al volver Solr se indexan enseguida.
type SearchIndex struct {
	Indexer Indexer
	Logger  *slog.Logger
	Delays  []time.Duration // reemplaza a RetryDelays (los tests usan esperas cortas)
	Jitter  func() float64
	Now     func() time.Time
}

// SearchIndexTypes son los eventos que llegan a forum.search-indexer.
var SearchIndexTypes = []string{model.EventApproved, model.EventDeleted, model.EventRated}

type summaryData struct {
	SummaryID string `json:"summaryId"`
}

func (h *SearchIndex) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *SearchIndex) Handle(ctx context.Context, msg Message) Decision {
	var data summaryData
	ev, err := parse(msg.Body, SearchIndexTypes, &data)
	log := h.Logger.With("eventId", firstNonEmpty(ev.EventID, msg.MessageID), "eventType", ev.EventType,
		"correlationId", ev.CorrelationID, "summaryId", data.SummaryID, "retries", msg.Retries)
	policy := retryPolicy{Delays: h.Delays, Jitter: h.Jitter}
	if err == nil && data.SummaryID == "" {
		err = permanent("falta data.summaryId")
	}
	if err != nil {
		return h.count(policy.decide(log, err, msg.Retries))
	}

	result, err := h.Indexer.Index(ctx, data.SummaryID)
	if err != nil {
		d := policy.decide(log, err, msg.Retries)
		d.Pause = errors.Is(err, search.ErrUnavailable)
		return h.count(d)
	}
	lag := h.now().Sub(ev.OccurredAt)
	indexLag.Set(max(lag, 0).Seconds())
	name := ResultIndexed
	if result == search.Removed {
		name = ResultRemoved
	}
	indexEvents.WithLabelValues(name).Inc()
	// lagMs sirve para medir RN-26: un aprobado aparece en menos de 1 minuto.
	log.Info("índice actualizado", "result", name, "lagMs", lag.Milliseconds())
	return Decision{Action: Ack}
}

func (h *SearchIndex) count(d Decision) Decision {
	switch d.Action {
	case Retry:
		indexEvents.WithLabelValues(ResultRetry).Inc()
	case DeadLetter:
		indexEvents.WithLabelValues(ResultDLQ).Inc()
	}
	return d
}
