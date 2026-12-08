package repository_test

// Tests de integración contra un MongoDB real (requisito 2.11 del enunciado).
// Se ejecutan sólo si está definida FORUM_TEST_MONGO_URI:
//
// Los puertos de MongoDB no se publican fuera de Docker: se corren en un
// contenedor conectado a la red de docker compose (ver el README):
//
//	docker run --rm --network estudiario_default -v "$PWD/services/forum-service:/src" -w /src \
//	  -e FORUM_TEST_MONGO_URI='mongodb://forum_svc:forum-local@mongo:27017/forum?authSource=forum' \
//	  golang:1.26-alpine go test ./internal/repository/

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/correlation"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/model"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/repository"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/search"
)

func newDB(t *testing.T) *mongo.Database {
	t.Helper()
	uri := os.Getenv("FORUM_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("FORUM_TEST_MONGO_URI no definida: se omiten los tests de integración con MongoDB")
	}
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Disconnect(context.Background()) })
	db := client.Database("forum")
	if err := repository.New(db).EnsureIndexes(context.Background()); err != nil {
		t.Fatalf("índices: %v", err)
	}
	// Los datos de prueba llevan la marca testAuthor: se borran al terminar,
	// para no dejar pendientes de prueba en la base de desarrollo.
	t.Cleanup(func() {
		ctx := context.Background()
		cur, err := db.Collection("summaries").Find(ctx, bson.D{{Key: "author.name", Value: testAuthor}})
		if err == nil {
			var docs []model.Summary
			_ = cur.All(ctx, &docs)
			for _, d := range docs {
				_, _ = db.Collection("ratings").DeleteMany(ctx, bson.D{{Key: "summaryId", Value: d.ID}})
			}
		}
		_, _ = db.Collection("summaries").DeleteMany(ctx, bson.D{{Key: "author.name", Value: testAuthor}})
		_, _ = db.Collection("idempotency").DeleteMany(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$regex", Value: "^test-integracion:"}}}})
	})
	return db
}

// testAuthor marca los datos que crean estos tests.
const testAuthor = "test-integracion"

func newID() string { return strings.ToLower(rand.Text()) }

// newSummary arma un resumen pendiente con una categoría única por test, para
// no depender de los datos de otros tests.
func newSummary(category string) model.Summary {
	now := time.Now().UTC().Truncate(time.Millisecond)
	return model.Summary{
		ID: newID(), Title: "Integrales dobles", Description: "Teoría y ejercicios resueltos",
		Category: category, CategoryKey: model.NormalizeKey(category),
		Tags: []string{"Parcial"}, TagKeys: []string{"parcial"},
		Author: model.Author{UserID: "autor-" + newID(), Name: testAuthor}, Source: model.SourceEstudiario,
		Status: model.StatusPending, File: model.FileRef{Key: "k", ContentType: "application/pdf", SizeBytes: 10},
		CreatedAt: now, UpdatedAt: now,
	}
}

// event arma un evento de prueba ya marcado como publicado: si el sistema está
// levantado mientras corren estos tests, el relay de forum-service no lo manda
// a RabbitMQ (sus datos son falsos y los consumidores lo mandarían a la DLQ).
func event(t string) model.OutboxEvent {
	now := time.Now().UTC()
	return model.OutboxEvent{EventID: newID(), EventType: t, EventVersion: 1, OccurredAt: now, Producer: "forum-service",
		Data: map[string]any{"x": 1}, PublishedAt: &now}
}

func TestDosModeracionesSimultaneasSoloGanaUna(t *testing.T) {
	db := newDB(t)
	repo, ctx := repository.New(db), context.Background()
	s := newSummary("rn23-" + newID())
	if err := repo.Create(ctx, s); err != nil {
		t.Fatal(err)
	}

	// 10 administradores aprueban o rechazan a la vez (RN-23, CA-18).
	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			mod := model.Moderation{To: model.StatusApproved, By: "admin", At: time.Now().UTC(), Event: event(model.EventApproved)}
			if i%2 == 1 {
				mod = model.Moderation{To: model.StatusRejected, Reason: "no", By: "admin", At: time.Now().UTC(), Event: event(model.EventRejected)}
			}
			errs[i] = repo.Moderate(ctx, s.ID, mod)
		}(i)
	}
	wg.Wait()

	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, model.ErrAlreadyModerated):
			t.Fatalf("error inesperado: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d moderaciones tuvieron efecto, se esperaba exactamente 1", ok)
	}
	got, err := repo.Get(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Outbox) != 1 {
		t.Errorf("outbox = %+v, se esperaba un único evento", got.Outbox)
	}
	if (got.Status == model.StatusApproved) != (got.Outbox[0].EventType == model.EventApproved) {
		t.Errorf("el estado %q no coincide con el evento %q", got.Status, got.Outbox[0].EventType)
	}
}

func TestModerarAlgoEliminadoOInexistenteEsNotFound(t *testing.T) {
	db := newDB(t)
	repo, ctx := repository.New(db), context.Background()
	s := newSummary("del-" + newID())
	_ = repo.Create(ctx, s)
	if err := repo.Delete(ctx, s.ID, "admin", time.Now().UTC(), event(model.EventDeleted)); err != nil {
		t.Fatal(err)
	}
	mod := model.Moderation{To: model.StatusApproved, By: "admin", At: time.Now().UTC(), Event: event(model.EventApproved)}
	if err := repo.Moderate(ctx, s.ID, mod); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("moderar un eliminado: err = %v, se esperaba ErrNotFound", err)
	}
	if err := repo.Delete(ctx, s.ID, "admin", time.Now().UTC(), event(model.EventDeleted)); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("eliminar dos veces: err = %v, se esperaba ErrNotFound", err)
	}
	if err := repo.Moderate(ctx, "no-existe", mod); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("moderar inexistente: err = %v, se esperaba ErrNotFound", err)
	}
}

func TestCalificarReemplazaElPuntajeAnterior(t *testing.T) {
	db := newDB(t)
	repo, ctx := repository.New(db), context.Background()
	s := newSummary("rating-" + newID())
	_ = repo.Create(ctx, s)

	_, _ = repo.Rate(ctx, s.ID, "ana", 2, time.Now())
	_, _ = repo.Rate(ctx, s.ID, "beto", 4, time.Now())
	r, err := repo.Rate(ctx, s.ID, "ana", 5, time.Now()) // CA-22: reemplaza el 2
	if err != nil {
		t.Fatal(err)
	}
	if r.Count != 2 || r.Average != 4.5 {
		t.Fatalf("rating = %+v, se esperaba promedio 4.5 con 2 calificaciones (RN-30, RN-31)", r)
	}
	got, _ := repo.Get(ctx, s.ID)
	if got.Rating != r {
		t.Errorf("el resumen guardó %+v, se esperaba %+v", got.Rating, r)
	}
}

// Calificaciones simultáneas no se pisan (ADR-004, deuda del §8 de
// ARCHITECTURE): 200 estudiantes califican a la vez, y 10 de ellos cambian su
// puntaje también a la vez. Antes, cada uno recalculaba el promedio y lo
// guardaba entero, y el último en guardar podía no incluir a los demás: con
// el código anterior este test falló 1 de cada 20 corridas (ADR-007, act. 2026-12-07).
func TestCalificacionesSimultaneasNoSePisan(t *testing.T) {
	db := newDB(t)
	repo, ctx := repository.New(db), context.Background()
	s := newSummary("rating-" + newID())
	if err := repo.Create(ctx, s); err != nil {
		t.Fatal(err)
	}
	const n = 200
	var wg sync.WaitGroup
	errs := make(chan error, 2*n)
	for i := range n {
		wg.Go(func() {
			if _, err := repo.Rate(ctx, s.ID, "u"+strconv.Itoa(i), 1+i%5, time.Now()); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	// Los 10 primeros pasan a 5, todos a la vez (RN-30).
	for i := range 10 {
		wg.Go(func() {
			if _, err := repo.Rate(ctx, s.ID, "u"+strconv.Itoa(i), 5, time.Now()); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	want := 0
	for i := range n {
		if i < 10 {
			want += 5
		} else {
			want += 1 + i%5
		}
	}
	got, err := repo.Get(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rating.Count != n || got.Rating.Sum != want || got.Rating.Average != float64(want)/n {
		t.Errorf("rating = %+v, se esperaba count %d, suma %d, promedio %.3f", got.Rating, n, want, float64(want)/n)
	}
}

// Un resumen calificado antes de guardar rating.sum la calcula del promedio y
// la cantidad la primera vez que se lo califica.
func TestCalificarUnResumenSinSuma(t *testing.T) {
	db := newDB(t)
	repo, ctx := repository.New(db), context.Background()
	s := newSummary("rating-" + newID())
	s.Rating = model.Rating{Average: 4.5, Count: 2} // como lo dejaba la versión anterior
	if err := repo.Create(ctx, s); err != nil {
		t.Fatal(err)
	}
	r, err := repo.Rate(ctx, s.ID, "carla", 3, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if r.Count != 3 || r.Sum != 12 || r.Average != 4 {
		t.Errorf("rating = %+v, se esperaba count 3, suma 12, promedio 4", r)
	}
}

func TestBusquedaSoloAprobadosConFiltrosYOrden(t *testing.T) {
	db := newDB(t)
	repo, search, ctx := repository.New(db), repository.NewSearch(db), context.Background()
	category := "Análisis " + newID()

	mk := func(title string, approve bool, ratings ...int) model.Summary {
		s := newSummary(category)
		s.Title = title
		_ = repo.Create(ctx, s)
		if approve {
			_ = repo.Moderate(ctx, s.ID, model.Moderation{To: model.StatusApproved, By: "a", At: time.Now().UTC(), Event: event(model.EventApproved)})
		}
		for i, sc := range ratings {
			_, _ = repo.Rate(ctx, s.ID, "u"+string(rune('a'+i)), sc, time.Now())
		}
		return s
	}
	bajo := mk("Guía de series", true, 2)
	alto := mk("Guía de integrales", true, 5, 4)
	mk("Pendiente de integrales", false, 5)

	q := model.SearchQuery{Category: model.NormalizeKey(category), Sort: model.SortRating, Page: 1, Size: 10}
	page, err := search.Search(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 2 || page.Items[0].ID != alto.ID || page.Items[1].ID != bajo.ID {
		t.Fatalf("resultado = %d items (total %d), se esperaban los 2 aprobados del mejor al peor calificado (CA-21)", len(page.Items), page.Total)
	}

	q.MinRating = 4
	if page, _ = search.Search(ctx, q); page.Total != 1 || page.Items[0].ID != alto.ID {
		t.Errorf("con minRating 4: total = %d, se esperaba sólo el de 4.5", page.Total)
	}

	q = model.SearchQuery{Text: "integrales", Category: model.NormalizeKey(category), Sort: model.SortRelevance, Page: 1, Size: 10}
	if page, _ = search.Search(ctx, q); page.Total != 1 || page.Items[0].ID != alto.ID {
		t.Errorf("texto 'integrales': total = %d, se esperaba sólo el aprobado que lo menciona", page.Total)
	}
}

func TestIdempotenciaReservaUnaSolaVez(t *testing.T) {
	db := newDB(t)
	repo, ctx := repository.New(db), context.Background()
	rec := model.IdempotencyRecord{ID: "test-integracion:" + newID(), RequestHash: "h1", CreatedAt: time.Now().UTC()}

	if _, reserved, err := repo.ReserveIdempotency(ctx, rec); err != nil || !reserved {
		t.Fatalf("primera reserva: reserved = %v, err = %v", reserved, err)
	}
	existing, reserved, err := repo.ReserveIdempotency(ctx, rec)
	if err != nil || reserved || existing.RequestHash != "h1" || existing.Done {
		t.Fatalf("segunda reserva: reserved = %v, existing = %+v, err = %v", reserved, existing, err)
	}
	if err := repo.CompleteIdempotency(ctx, rec.ID, "doc-1"); err != nil {
		t.Fatal(err)
	}
	existing, _, _ = repo.ReserveIdempotency(ctx, rec)
	if !existing.Done || existing.DocumentID != "doc-1" {
		t.Errorf("después de completar: %+v", existing)
	}
}

// solrCaido es Solr sin responder, para probar el listado desde MongoDB.
type solrCaido struct{}

func (solrCaido) Search(context.Context, model.SearchQuery) (model.Page, error) {
	return model.Page{}, errors.Join(model.ErrSearchUnavailable, errors.New("solr no responde"))
}

// POSTMORTEM, acción 2: con Solr caído, el listado sin texto sale de MongoDB
// con los mismos filtros, orden y paginación (ADR-006).
func TestListadoDesdeMongoConSolrCaido(t *testing.T) {
	db := newDB(t)
	repo, ctx := repository.New(db), context.Background()
	list := &search.ListFallback{Primary: solrCaido{}, Fallback: repository.NewSearch(db), Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	category := "Física " + newID()

	approve := func(title string, tags []string, score int, publishedAt time.Time) model.Summary {
		s := newSummary(category)
		s.Title, s.Tags, s.TagKeys = title, tags, tags
		if err := repo.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
		if err := repo.Moderate(ctx, s.ID, model.Moderation{To: model.StatusApproved, By: "a", At: publishedAt, Event: event(model.EventApproved)}); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Rate(ctx, s.ID, "u-"+newID(), score, time.Now()); err != nil {
			t.Fatal(err)
		}
		return s
	}
	t0 := time.Now().UTC().Truncate(time.Millisecond)
	viejo := approve("Cinemática", []string{"parcial"}, 5, t0.Add(-2*time.Hour))
	medio := approve("Dinámica", []string{"final"}, 2, t0.Add(-time.Hour))
	nuevo := approve("Energía", []string{"parcial"}, 4, t0)
	pendiente := newSummary(category)
	_ = repo.Create(ctx, pendiente)

	ids := func(p model.Page) []string {
		out := []string{}
		for _, s := range p.Items {
			out = append(out, s.ID)
		}
		return out
	}
	key := model.NormalizeKey(category)
	for _, c := range []struct {
		name  string
		q     model.SearchQuery
		total int
		want  []string
	}{
		{"por fecha", model.SearchQuery{Category: key, Sort: model.SortDate, Page: 1, Size: 10}, 3, []string{nuevo.ID, medio.ID, viejo.ID}},
		{"por calificación", model.SearchQuery{Category: key, Sort: model.SortRating, Page: 1, Size: 10}, 3, []string{viejo.ID, nuevo.ID, medio.ID}},
		{"segunda página", model.SearchQuery{Category: key, Sort: model.SortDate, Page: 2, Size: 2}, 3, []string{viejo.ID}},
		{"etiqueta", model.SearchQuery{Category: key, Tags: []string{"parcial"}, Sort: model.SortDate, Page: 1, Size: 10}, 2, []string{nuevo.ID, viejo.ID}},
		{"calificación mínima", model.SearchQuery{Category: key, MinRating: 4, Sort: model.SortDate, Page: 1, Size: 10}, 2, []string{nuevo.ID, viejo.ID}},
	} {
		page, err := list.Search(ctx, c.q)
		if err != nil || page.Total != c.total || !slices.Equal(ids(page), c.want) {
			t.Errorf("%s: total %d, ids %v, err %v; se esperaban total %d e ids %v", c.name, page.Total, ids(page), err, c.total, c.want)
		}
	}
}

// Calificar guarda summary.rated en el outbox en la misma escritura que el
// promedio: el indexador lo recibe por la cola forum.search-indexer y el
// filtro por calificación mínima lo ve en segundos, sin esperar la
// reconciliación (ADR-006, actualización del 2026-12-07). Al publicarse, el
// evento se saca del outbox, para que el documento no crezca con cada
// calificación.
func TestCalificarAvisaAlIndexador(t *testing.T) {
	db := newDB(t)
	repo, ctx := repository.New(db), context.Background()
	s := newSummary("rating-indice-" + newID())
	_ = repo.Create(ctx, s)
	_ = repo.Moderate(ctx, s.ID, model.Moderation{To: model.StatusApproved, By: "a", At: time.Now().UTC(), Event: event(model.EventApproved)})

	ratedAt := time.Now().UTC().Truncate(time.Millisecond)
	// El correlationId lo puede elegir el cliente: uno que empieza con "$" no
	// se tiene que leer como un campo del pipeline.
	rateCtx := correlation.WithID(ctx, "$rating.sum")
	if _, err := repo.Rate(rateCtx, s.ID, "ana", 4, ratedAt); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	var rated *model.OutboxEvent
	for i, ev := range got.Outbox {
		if ev.EventType == model.EventRated {
			rated = &got.Outbox[i]
		}
	}
	if rated == nil {
		t.Fatal("calificar no guardó summary.rated en el outbox: el indexador no se entera hasta la reconciliación")
	}
	if rated.PublishedAt != nil || rated.Data["summaryId"] != s.ID || !rated.OccurredAt.Equal(ratedAt) || got.Rating.Average != 4 {
		t.Errorf("evento = %+v, rating %+v; se esperaba sin publicar, del resumen %s, a las %v, con promedio 4", rated, got.Rating, s.ID, ratedAt)
	}
	if _, ok := rated.Data["userId"]; ok {
		t.Error("summary.rated no tiene que llevar quién calificó")
	}
	// El promedio y la cantidad del evento son los de la misma escritura.
	var rr struct {
		Average float64 `bson:"average"`
		Count   int     `bson:"count"`
	}
	b, _ := bson.Marshal(rated.Data["rating"])
	if err := bson.Unmarshal(b, &rr); err != nil || rr.Average != 4 || rr.Count != 1 {
		t.Errorf("data.rating = %+v (%v); se esperaba promedio 4 y 1 voto", rr, err)
	}
	if rated.CorrelationID != "$rating.sum" {
		t.Errorf("correlationId = %q; se esperaba el texto tal cual", rated.CorrelationID)
	}

	// Al publicarlo, el relay lo saca del outbox; los de moderación quedan marcados.
	if err := repo.MarkPublished(ctx, model.PendingEvent{SummaryID: s.ID, Event: *rated}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.Get(ctx, s.ID)
	for _, ev := range got.Outbox {
		if ev.EventType == model.EventRated {
			t.Errorf("summary.rated publicado sigue en el outbox: %+v", ev)
		}
	}
	if len(got.Outbox) != 1 || got.Outbox[0].EventType != model.EventApproved {
		t.Errorf("outbox = %+v, se esperaba sólo el summary.approved", got.Outbox)
	}
}
