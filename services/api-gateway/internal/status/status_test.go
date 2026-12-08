package status

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// servicio levanta un /health falso con la respuesta que se le pida.
func servicio(t *testing.T, h http.HandlerFunc) *url.URL {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func responde(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}
}

func TestClasificaCadaServicioYRespetaElOrden(t *testing.T) {
	ok := servicio(t, responde(http.StatusOK, `{"status":"ok","service":"users-service"}`))
	degradado := servicio(t, responde(http.StatusServiceUnavailable, `{"status":"degraded","service":"planner-service"}`))
	error500 := servicio(t, responde(http.StatusInternalServerError, `{}`))
	sinCuerpo := servicio(t, responde(http.StatusServiceUnavailable, `no es json`))

	// Una dirección donde no escucha nadie: el servidor se cierra enseguida.
	cerrado := httptest.NewServer(http.NotFoundHandler())
	caido, _ := url.Parse(cerrado.URL)
	cerrado.Close()

	fuera := false
	c := &Checker{
		Self: "api-gateway",
		Targets: []Target{
			{Name: "users-service", URL: ok},
			{Name: "planner-service", URL: degradado},
			{Name: "forum-service", URL: caido, Instance: func() string { return "forum-service-2" }, InRotation: func() bool { return fuera }},
			{Name: "uno-con-500", URL: error500},
			{Name: "uno-con-503-raro", URL: sinCuerpo},
		},
		GrafanaURL: "http://localhost:3000",
		Client:     &http.Client{},
		Now:        func() time.Time { return time.Date(2026, 12, 8, 20, 15, 3, 0, time.UTC) },
	}

	got := c.Check(context.Background())

	if got.CheckedAt != "2026-12-08T20:15:03Z" || got.GrafanaURL != "http://localhost:3000" {
		t.Fatalf("checkedAt o grafanaUrl inesperados: %+v", got)
	}
	want := []struct{ name, instance, status, detail string }{
		{"api-gateway", "api-gateway", StatusOK, ""},
		{"users-service", "users-service", StatusOK, ""},
		{"planner-service", "planner-service", StatusDegraded, "la base no responde"},
		{"forum-service", "forum-service-2", StatusDown, "no se pudo conectar"},
		{"uno-con-500", "uno-con-500", StatusDown, "respondió 500"},
		{"uno-con-503-raro", "uno-con-503-raro", StatusDown, "respondió 503"},
	}
	if len(got.Services) != len(want) {
		t.Fatalf("se esperaban %d servicios, llegaron %d", len(want), len(got.Services))
	}
	for i, w := range want {
		s := got.Services[i]
		if s.Name != w.name || s.Instance != w.instance || s.Status != w.status || s.Detail != w.detail {
			t.Errorf("servicio %d: got %+v, want %+v", i, s, w)
		}
	}
	if r := got.Services[3].InRotation; r == nil || *r {
		t.Errorf("forum-service-2 tiene que estar fuera de la rotación: %v", r)
	}
	if got.Services[1].InRotation != nil {
		t.Error("inRotation sólo va en forum-service")
	}
}

func TestUnServicioColgadoNoFrenaALosDemas(t *testing.T) {
	colgado := servicio(t, func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done() // nunca responde
	})
	ok := servicio(t, responde(http.StatusOK, `{"status":"ok"}`))

	c := &Checker{
		Self: "api-gateway",
		Targets: []Target{
			{Name: "colgado-1", URL: colgado},
			{Name: "colgado-2", URL: colgado},
			{Name: "sano", URL: ok},
		},
		Client:  &http.Client{},
		Timeout: 300 * time.Millisecond,
	}

	start := time.Now()
	got := c.Check(context.Background())
	elapsed := time.Since(start)

	// En paralelo: tarda lo de un timeout, no la suma de los dos colgados.
	if elapsed > 550*time.Millisecond {
		t.Fatalf("tardó %v: los chequeos no van en paralelo", elapsed)
	}
	for _, i := range []int{1, 2} {
		if s := got.Services[i]; s.Status != StatusDown || s.Detail != "no respondió en 300 ms" {
			t.Errorf("colgado: got %+v", s)
		}
	}
	if got.Services[3].Status != StatusOK {
		t.Errorf("el sano tiene que quedar ok: %+v", got.Services[3])
	}
}

func TestTimeoutPorDefectoDeDosSegundos(t *testing.T) {
	if CheckTimeout != 2*time.Second {
		t.Fatalf("CheckTimeout = %v; la pantalla y el ADR-005 dicen 2 s", CheckTimeout)
	}
	if got := humanDuration(CheckTimeout); got != "2 s" {
		t.Errorf("humanDuration(2 s) = %q", got)
	}
}

func TestHandlerRespondeJSONSinCache(t *testing.T) {
	ok := servicio(t, responde(http.StatusOK, `{"status":"ok"}`))
	c := &Checker{Self: "api-gateway", Targets: []Target{{Name: "users-service", URL: ok}}, Client: &http.Client{}}

	rec := httptest.NewRecorder()
	c.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/status", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"checkedAt", "grafanaUrl", "services"} {
		if _, ok := body[k]; !ok {
			t.Errorf("falta %q en la respuesta: %s", k, rec.Body.String())
		}
	}
	svc := body["services"].([]any)[0].(map[string]any)
	if _, ok := svc["latencyMs"]; !ok {
		t.Error("latencyMs tiene que estar aunque sea 0")
	}
	if _, ok := svc["inRotation"]; ok {
		t.Error("inRotation no va en el gateway")
	}
}
