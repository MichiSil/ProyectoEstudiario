package status

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// prometheus levanta un /api/v1/alerts falso.
func prometheus(t *testing.T, code int, body string) *url.URL {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/alerts" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return u
}

const alertasDePrometheus = `{"status":"success","data":{"alerts":[
 {"labels":{"alertname":"MensajesEnLaDLQ","severity":"warning"},"annotations":{"summary":"Hay mails en notifications.dlq"},"state":"firing","activeAt":"2026-12-09T10:05:00Z"},
 {"labels":{"alertname":"ConfirmarLento","severity":"warning"},"annotations":{"summary":"Confirmar está lento"},"state":"pending","activeAt":"2026-12-09T10:00:00Z"},
 {"labels":{"alertname":"ServicioSinResponder","severity":"critical"},"annotations":{"summary":"Un servicio no responde","description":"Prometheus no lee sus métricas"},"state":"firing","activeAt":"2026-12-09T10:07:30.123Z"},
 {"labels":{"alertname":"Vieja","severity":"warning"},"annotations":{},"state":"inactive","activeAt":"2026-12-09T09:00:00Z"}
]}}`

func TestLeeLasAlertasActivasYLasOrdena(t *testing.T) {
	c := &Checker{Self: "api-gateway", Client: &http.Client{}, Prometheus: prometheus(t, http.StatusOK, alertasDePrometheus)}

	got := c.Check(context.Background())

	if got.AlertsError != "" {
		t.Fatalf("alertsError = %q", got.AlertsError)
	}
	want := []struct{ name, state, severity, since string }{
		{"ServicioSinResponder", AlertFiring, "critical", "2026-12-09T10:07:30Z"},
		{"MensajesEnLaDLQ", AlertFiring, "warning", "2026-12-09T10:05:00Z"},
		{"ConfirmarLento", AlertPending, "warning", "2026-12-09T10:00:00Z"},
	}
	if len(got.Alerts) != len(want) {
		t.Fatalf("alertas = %+v; se esperaban %d (la inactiva no va)", got.Alerts, len(want))
	}
	for i, w := range want {
		a := got.Alerts[i]
		if a.Name != w.name || a.State != w.state || a.Severity != w.severity || a.Since != w.since {
			t.Errorf("alerta %d = %+v, se esperaba %+v", i, a, w)
		}
	}
	if got.Alerts[0].Description != "Prometheus no lee sus métricas" || got.Alerts[0].Summary != "Un servicio no responde" {
		t.Errorf("faltan summary o description: %+v", got.Alerts[0])
	}
}

func TestSinAlertasEsUnaListaVacia(t *testing.T) {
	c := &Checker{Self: "api-gateway", Client: &http.Client{},
		Prometheus: prometheus(t, http.StatusOK, `{"status":"success","data":{"alerts":[]}}`)}
	got := c.Check(context.Background())
	if got.Alerts == nil || len(got.Alerts) != 0 || got.AlertsError != "" {
		t.Fatalf("alerts = %#v, alertsError = %q", got.Alerts, got.AlertsError)
	}
}

func TestPrometheusConProblemasNoRompeElEstado(t *testing.T) {
	sano := servicio(t, responde(http.StatusOK, `{"status":"ok"}`))
	cerrado := httptest.NewServer(http.NotFoundHandler())
	caido, _ := url.Parse(cerrado.URL)
	cerrado.Close()
	colgado := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(colgado.Close)
	lento, _ := url.Parse(colgado.URL)

	casos := []struct {
		nombre string
		prom   *url.URL
		error  string
	}{
		{"sin configurar", nil, "las alertas no están configuradas (falta PROMETHEUS_URL)"},
		{"caído", caido, "no se pudo conectar con Prometheus"},
		{"colgado", lento, "Prometheus no respondió en 300 ms"},
		{"error 500", prometheus(t, http.StatusInternalServerError, `{}`), "Prometheus respondió 500"},
		{"cuerpo raro", prometheus(t, http.StatusOK, `{"status":"error"}`), "Prometheus respondió algo que no se entiende"},
	}
	for _, tc := range casos {
		t.Run(tc.nombre, func(t *testing.T) {
			c := &Checker{Self: "api-gateway", Targets: []Target{{Name: "users-service", URL: sano}},
				Client: &http.Client{}, Prometheus: tc.prom, Timeout: 300 * time.Millisecond}
			got := c.Check(context.Background())
			if got.AlertsError != tc.error {
				t.Errorf("alertsError = %q, se esperaba %q", got.AlertsError, tc.error)
			}
			if got.Alerts == nil || len(got.Alerts) != 0 {
				t.Errorf("alerts tiene que ser una lista vacía: %#v", got.Alerts)
			}
			if got.Services[1].Status != StatusOK {
				t.Errorf("el estado de los servicios no tiene que cambiar: %+v", got.Services[1])
			}
		})
	}
}
