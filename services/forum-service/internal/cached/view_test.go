package cached_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/cache"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/model"
)

// La caché guarda sólo lo que sale en la respuesta, no el documento de
// MongoDB (ADR-007, actualización del 2026-12-07).
func TestLaCacheGuardaSoloLaVista(t *testing.T) {
	c := cache.NewLocal()
	e := newEnv(t, c)
	id := e.approved(t, "Integrales dobles", "Análisis II")
	if _, err := e.svc.Get(context.Background(), anyone, id); err != nil {
		t.Fatal(err)
	}
	raw, err := c.Get("forum:v2:summary:" + id)
	if err != nil {
		t.Fatalf("el detalle no quedó en la caché: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Outbox", "outbox", "Author", "Email", "UserID", "File", "Key", "CategoryKey", "TagKeys", "ModeratedBy", "UpdatedAt"} {
		if _, ok := fields[f]; ok {
			t.Errorf("la entrada guarda %q, que no sale en la respuesta", f)
		}
	}
	s := string(raw)
	for _, dato := range []string{"ana@example.com", student.UserID, admin.UserID} {
		if strings.Contains(s, `"`+dato+`"`) {
			t.Errorf("la entrada contiene %q: %s", dato, s)
		}
	}
}

// Leído de la caché o de la base, el detalle se muestra igual.
func TestElDetalleDeLaCacheEsIgualAlDeLaBase(t *testing.T) {
	e := newEnv(t, cache.NewLocal())
	id := e.approved(t, "Integrales dobles", "Análisis II")
	ctx := context.Background()
	if _, err := e.svc.Rate(ctx, anyone, id, 4); err != nil {
		t.Fatal(err)
	}
	miss, err := e.svc.Get(ctx, anyone, id)
	if err != nil {
		t.Fatal(err)
	}
	hit, err := e.svc.Get(ctx, anyone, id)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := model.ViewOf(miss), model.ViewOf(hit); !reflect.DeepEqual(normalizar(a), normalizar(b)) {
		t.Errorf("detalle de la base = %+v\ndetalle de la caché = %+v", a, b)
	}
	page := e.list(t, "")
	again := e.list(t, "")
	if !reflect.DeepEqual(vistas(page), vistas(again)) {
		t.Errorf("listado de la base = %+v\nlistado de la caché = %+v", vistas(page), vistas(again))
	}
}

// Descargar y calificar deciden con el documento: siempre lo leen de MongoDB,
// aunque el detalle esté en la caché.
func TestDescargarYCalificarLeenDeLaBase(t *testing.T) {
	e := newEnv(t, cache.NewLocal())
	id := e.approved(t, "Integrales dobles", "Análisis II")
	ctx := context.Background()
	if _, err := e.svc.Get(ctx, anyone, id); err != nil { // queda en la caché
		t.Fatal(err)
	}
	gets0, _ := e.db.reads()
	_, body, err := e.svc.Download(ctx, anyone, id)
	if err != nil {
		t.Fatalf("descarga: %v", err)
	}
	body.Close()
	if gets, _ := e.db.reads(); gets != gets0+1 {
		t.Errorf("la descarga no leyó de la base")
	}
	// El autor no puede calificar su propio resumen (RN-29): hace falta el
	// autor, que la vista de la caché no tiene.
	if _, err := e.svc.Rate(ctx, student, id, 5); err != model.ErrOwnSummary {
		t.Errorf("el autor calificó su propio resumen: %v", err)
	}
}

func normalizar(v model.SummaryView) model.SummaryView {
	// El controller responde [] si no hay etiquetas, y las fechas en UTC.
	if len(v.Tags) == 0 {
		v.Tags = nil
	}
	v.CreatedAt = v.CreatedAt.UTC().Round(0)
	if v.PublishedAt != nil {
		t := v.PublishedAt.UTC().Round(0)
		v.PublishedAt = &t
	}
	return v
}

func vistas(p model.Page) []model.SummaryView {
	out := []model.SummaryView{}
	for _, s := range p.Items {
		out = append(out, normalizar(model.ViewOf(s)))
	}
	return out
}
