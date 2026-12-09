package repository

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/correlation"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/model"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/tracing"
)

// UnpublishedEvents devuelve hasta limit eventos del outbox que todavía no se
// publicaron, en el orden en que se guardaron dentro de cada resumen
// (ADR-005, 3.3). Usa el índice sobre outbox.publishedAt.
func (m *Mongo) UnpublishedEvents(ctx context.Context, limit int) (events []model.PendingEvent, err error) {
	err = m.run(ctx, func(ctx context.Context) error {
		cur, err := m.summaries.Find(ctx,
			bson.D{{Key: "outbox", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "publishedAt", Value: nil}}}}}},
			options.Find().SetProjection(bson.D{{Key: "outbox", Value: 1}}).SetLimit(int64(limit)))
		if err != nil {
			return err
		}
		var docs []model.Summary
		if err := cur.All(ctx, &docs); err != nil {
			return err
		}
		for _, d := range docs {
			for _, ev := range d.Outbox {
				if ev.PublishedAt == nil && len(events) < limit {
					events = append(events, model.PendingEvent{SummaryID: d.ID, Event: ev})
				}
			}
		}
		return nil
	})
	return events, err
}

// MarkPublished marca un evento del outbox como publicado. No toca updatedAt:
// publicar no es un cambio del resumen.
//
// Un summary.rated, en cambio, se saca del outbox: hay uno por calificación y
// no es historia del resumen (ver model.EventRated).
func (m *Mongo) MarkPublished(ctx context.Context, p model.PendingEvent, at time.Time) error {
	return m.run(ctx, func(ctx context.Context) error {
		filter := bson.D{{Key: "_id", Value: p.SummaryID}, {Key: "outbox.eventId", Value: p.Event.EventID}}
		update := bson.D{{Key: "$set", Value: bson.D{{Key: "outbox.$.publishedAt", Value: at}}}}
		if p.Event.EventType == model.EventRated {
			update = bson.D{{Key: "$pull", Value: bson.D{{Key: "outbox", Value: bson.D{{Key: "eventId", Value: p.Event.EventID}}}}}}
		}
		_, err := m.summaries.UpdateOne(ctx, filter, update)
		return err
	})
}

// ratedEvent arma el summary.rated que Rate guarda en el outbox, con el sobre
// común del ADR-005 (3.2). Lo arma el repositorio, y no el service como los
// de moderación, porque Rate tiene la misma firma en la caché
// (internal/cached): así el evento se guarda en la misma escritura que el
// promedio sin cambiar esa interfaz. data no lleva quién calificó; el promedio
// y la cantidad los completa addToRating con los que calcula (ratedEventExpr).
func ratedEvent(ctx context.Context, summaryID string, at time.Time) model.OutboxEvent {
	return model.OutboxEvent{
		EventID:       model.NewEventID(),
		EventType:     model.EventRated,
		EventVersion:  1,
		OccurredAt:    at,
		Producer:      "forum-service",
		CorrelationID: correlation.ID(ctx),
		TraceParent:   tracing.TraceParent(ctx),
		Data:          map[string]any{"summaryId": summaryID, "ratedAt": at},
	}
}

// ratedEventExpr es el evento como expresión de un pipeline de actualización:
// data.rating sale de $rating.average y $rating.count, ya calculados en las
// etapas anteriores. Todo lo demás va con $literal: en un pipeline, un texto
// que empieza con "$" se leería como un campo, y el correlationId lo puede
// elegir el cliente.
func ratedEventExpr(ev model.OutboxEvent) bson.D {
	lit := func(v any) bson.D { return bson.D{{Key: "$literal", Value: v}} }
	doc := bson.D{
		{Key: "eventId", Value: lit(ev.EventID)},
		{Key: "eventType", Value: lit(ev.EventType)},
		{Key: "eventVersion", Value: lit(ev.EventVersion)},
		{Key: "occurredAt", Value: lit(ev.OccurredAt)},
		{Key: "producer", Value: lit(ev.Producer)},
	}
	if ev.CorrelationID != "" {
		doc = append(doc, bson.E{Key: "correlationId", Value: lit(ev.CorrelationID)})
	}
	if ev.TraceParent != "" {
		doc = append(doc, bson.E{Key: "traceparent", Value: lit(ev.TraceParent)})
	}
	return append(doc,
		bson.E{Key: "data", Value: bson.D{
			{Key: "summaryId", Value: lit(ev.Data["summaryId"])},
			{Key: "rating", Value: bson.D{{Key: "average", Value: "$rating.average"}, {Key: "count", Value: "$rating.count"}}},
			{Key: "ratedAt", Value: lit(ev.Data["ratedAt"])},
		}},
		bson.E{Key: "publishedAt", Value: nil},
	)
}
