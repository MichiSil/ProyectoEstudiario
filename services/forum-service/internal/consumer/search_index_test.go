package consumer

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/model"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/search"
)

// fakeSolr es un core de Solr en memoria que entiende /update (agregar y
// borrar) y /admin/ping. Con down = true responde 503, como un Solr caído
// detrás de un proxy; con close() deja de aceptar conexiones.
type fakeSolr struct {
	mu      sync.Mutex
	docs    map[string]search.Doc
	updates int
	down    bool
	srv     *httptest.Server
}

func newFakeSolr(t *testing.T) *fakeSolr {
	f := &fakeSolr{docs: map[string]search.Doc{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSolr) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		http.Error(w, "caído", http.StatusServiceUnavailable)
		return
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/admin/ping"):
		_, _ = io.WriteString(w, `{"status":"OK"}`)
	case strings.HasSuffix(r.URL.Path, "/update"):
		body, _ := io.ReadAll(r.Body)
		f.updates++
		var docs []search.Doc
		if json.Unmarshal(body, &docs) == nil {
			for _, d := range docs {
				f.docs[d.ID] = d
			}
			return
		}
		var del struct {
			Delete []string `json:"delete"`
		}
		_ = json.Unmarshal(body, &del)
		for _, id := range del.Delete {
			delete(f.docs, id)
		}
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeSolr) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

func (f *fakeSolr) snapshot() map[string]search.Doc {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]search.Doc, len(f.docs))
	for k, v := range f.docs {
		out[k] = v
	}
	return out
}

// mongo es MongoDB en memoria: el indexador sólo usa GetMany.
type mongo map[string]model.Summary

func (m mongo) GetMany(_ context.Context, ids []string) ([]model.Summary, error) {
	var out []model.Summary
	for _, id := range ids {
		if s, ok := m[id]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m mongo) EachApproved(context.Context, func(model.Summary) error) error { return nil }

func approved(id string, avg float64, count int) model.Summary {
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	return model.Summary{ID: id, Title: "Integrales dobles", Category: "Análisis II", CategoryKey: "analisis ii",
		Source: model.SourceEstudiario, Status: model.StatusApproved, Rating: model.Rating{Average: avg, Count: count},
		CreatedAt: at, UpdatedAt: at, PublishedAt: &at}
}

func message(t *testing.T, eventID, eventType, summaryID string, retries int) Message {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"eventId": eventID, "eventType": eventType, "eventVersion": 1,
		"occurredAt": time.Now().UTC().Add(-2 * time.Second), "producer": "forum-service",
		"data": map[string]any{"summaryId": summaryID},
	})
	if err != nil {
		t.Fatal(err)
	}
	return Message{Body: body, MessageID: eventID, Retries: retries}
}

type setup struct {
	solr    *fakeSolr
	db      mongo
	h       *SearchIndex
	changed int
}

func newSetup(t *testing.T) *setup {
	s := &setup{solr: newFakeSolr(t), db: mongo{}}
	ix := &search.Indexer{Solr: search.NewSolr(s.solr.srv.URL + "/solr/summaries"), Source: s.db,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Changed: func(context.Context) { s.changed++ }}
	s.h = &SearchIndex{Indexer: ix, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Jitter: func() float64 { return 0.5 }} // sin variación: esperas exactas
	return s
}

func TestSolrCaidoElEventoVaAReintentoYPausaElConsumo(t *testing.T) {
	s := newSetup(t)
	s.db["r1"] = approved("r1", 0, 0)
	s.solr.setDown(true)
	retries := testutil.ToFloat64(indexEvents.WithLabelValues("retry"))

	// Cada intento espera lo que dice el ADR-005 (3.5): 1, 2, 4, 8 y 16 s.
	for i, want := range RetryDelays {
		d := s.h.Handle(context.Background(), message(t, "ev-1", model.EventApproved, "r1", i))
		if d.Action != Retry || d.Delay != want || !d.Pause {
			t.Fatalf("intento %d con Solr caído: %+v; se esperaba Retry a los %v con pausa", i, d, want)
		}
	}
	if got := testutil.ToFloat64(indexEvents.WithLabelValues("retry")) - retries; got != 5 {
		t.Errorf("forum_search_index_events_total{result=retry} subió %v, se esperaba 5", got)
	}
	if s.changed != 0 {
		t.Error("con Solr caído no se tiene que invalidar el listado")
	}

	// Agotados los reintentos, a la DLQ (y lo corrige la reconciliación).
	d := s.h.Handle(context.Background(), message(t, "ev-1", model.EventApproved, "r1", len(RetryDelays)))
	if d.Action != DeadLetter || !strings.Contains(d.Reason, "reintentos agotados") {
		t.Fatalf("reintentos agotados: %+v; se esperaba DeadLetter", d)
	}

	// Solr vuelve: el reintento lo indexa.
	s.solr.setDown(false)
	if d := s.h.Handle(context.Background(), message(t, "ev-1", model.EventApproved, "r1", 2)); d.Action != Ack {
		t.Fatalf("con Solr de vuelta: %+v; se esperaba Ack", d)
	}
	if _, ok := s.solr.snapshot()["r1"]; !ok || s.changed != 1 {
		t.Errorf("r1 no quedó en el índice (changed = %d)", s.changed)
	}
}

func TestSolrSinConexionTambienEsReintento(t *testing.T) {
	s := newSetup(t)
	s.db["r1"] = approved("r1", 0, 0)
	s.solr.srv.Close() // ni siquiera acepta conexiones
	d := s.h.Handle(context.Background(), message(t, "ev-1", model.EventApproved, "r1", 0))
	if d.Action != Retry || !d.Pause {
		t.Fatalf("Solr sin conexión: %+v; se esperaba Retry con pausa", d)
	}
}

func TestEventoRepetidoDejaElIndiceIgual(t *testing.T) {
	s := newSetup(t)
	s.db["r1"] = approved("r1", 4, 2)
	msg := message(t, "ev-1", model.EventApproved, "r1", 0)

	// El mismo summary.approved dos veces (por ejemplo, el relay lo publicó de
	// nuevo, o lo consumieron las dos instancias): las dos veces se confirma.
	for i := range 2 {
		if d := s.h.Handle(context.Background(), msg); d.Action != Ack {
			t.Fatalf("vez %d: %+v; se esperaba Ack", i+1, d)
		}
	}
	got := s.solr.snapshot()
	if len(got) != 1 || got["r1"].RatingAvg != 4 || got["r1"].RatingCount != 2 {
		t.Fatalf("índice = %+v; se esperaba sólo r1 con promedio 4 y 2 votos", got)
	}

	// Un summary.approved viejo que llega después del summary.deleted no
	// revive el resumen: el indexador mira el estado actual en MongoDB.
	deleted := s.db["r1"]
	deleted.Status = model.StatusDeleted
	s.db["r1"] = deleted
	for _, m := range []Message{message(t, "ev-2", model.EventDeleted, "r1", 0), msg} {
		if d := s.h.Handle(context.Background(), m); d.Action != Ack {
			t.Fatalf("%+v; se esperaba Ack", d)
		}
	}
	if got := s.solr.snapshot(); len(got) != 0 {
		t.Fatalf("índice = %+v; el resumen eliminado no tiene que volver", got)
	}
}

func TestCalificacionActualizaElPromedioEnElIndice(t *testing.T) {
	s := newSetup(t)
	s.db["r1"] = approved("r1", 0, 0)
	_ = s.h.Handle(context.Background(), message(t, "ev-1", model.EventApproved, "r1", 0))
	s.db["r1"] = approved("r1", 4.5, 2)
	if d := s.h.Handle(context.Background(), message(t, "ev-2", model.EventRated, "r1", 0)); d.Action != Ack {
		t.Fatalf("summary.rated: %+v", d)
	}
	if got := s.solr.snapshot()["r1"]; got.RatingAvg != 4.5 || got.RatingCount != 2 {
		t.Errorf("en el índice: promedio %v y %d votos; se esperaba 4.5 y 2", got.RatingAvg, got.RatingCount)
	}
}

func TestMensajesInvalidosVanDirectoALaDLQ(t *testing.T) {
	s := newSetup(t)
	cases := map[string][]byte{
		"JSON inválido":       []byte("{"),
		"tipo desconocido":    message(t, "ev", "summary.rejected", "r1", 0).Body,
		"sin summaryId":       message(t, "ev", model.EventApproved, "", 0).Body,
		"versión desconocida": []byte(`{"eventId":"ev","eventType":"summary.approved","eventVersion":2,"data":{"summaryId":"r1"}}`),
	}
	for name, body := range cases {
		if d := s.h.Handle(context.Background(), Message{Body: body}); d.Action != DeadLetter || d.Pause {
			t.Errorf("%s: %+v; se esperaba DeadLetter sin pausa", name, d)
		}
	}
	if s.solr.updates != 0 {
		t.Error("un mensaje inválido no tiene que llegar a Solr")
	}
}
