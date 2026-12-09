// Package status arma el estado de los servicios que ve el administrador en
// la pantalla "Estado del sistema" (GET /api/admin/status).
//
// El gateway consulta en paralelo el GET /health de cada servicio y de cada
// instancia de forum-service, con un timeout por chequeo, y responde siempre
// 200 con el resultado de cada uno, aunque alguno esté caído. No tiene lógica
// de negocio ni reintenta: es una foto del momento (ADR-005, actualización del
// 2026-12-08).
package status

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// CheckTimeout es lo máximo que se espera el /health de cada servicio. Los
// chequeos van en paralelo, así que la respuesta entera tarda poco más que esto.
const CheckTimeout = 2 * time.Second

// Estados posibles de un servicio.
const (
	StatusOK       = "ok"       // respondió 200
	StatusDegraded = "degraded" // respondió 503 "degraded": anda, pero su base no
	StatusDown     = "down"     // no respondió, tardó demasiado o respondió otra cosa
)

// Target es un servicio (o una instancia) a consultar.
type Target struct {
	Name     string        // nombre del servicio, por ejemplo forum-service
	Instance func() string // nombre de la instancia, por ejemplo forum-service-2
	URL      *url.URL      // dirección base; se consulta URL + /health
	// InRotation, si no es nil, dice si la instancia está en la rotación del
	// balanceador (sólo forum-service).
	InRotation func() bool
}

// Service es el estado de un servicio en la respuesta.
type Service struct {
	Name       string `json:"name"`
	Instance   string `json:"instance"`
	Status     string `json:"status"`
	LatencyMs  int64  `json:"latencyMs"`
	InRotation *bool  `json:"inRotation,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// Response es el cuerpo de GET /api/admin/status. El formato está acordado con
// la pantalla del frontend: si cambia, hay que cambiar las dos.
type Response struct {
	CheckedAt  string    `json:"checkedAt"`
	GrafanaURL string    `json:"grafanaUrl"`
	Services   []Service `json:"services"`
	// Alerts son las alertas de Prometheus activas (firing o pending). Nunca es
	// null: sin alertas es una lista vacía.
	Alerts []Alert `json:"alerts"`
	// AlertsError explica por qué no se pudieron leer las alertas (Prometheus
	// caído o sin configurar). Vacío si se leyeron bien.
	AlertsError string `json:"alertsError,omitempty"`
}

// Checker consulta los servicios.
type Checker struct {
	Self       string   // nombre del propio gateway; si respondió, está vivo
	Targets    []Target // en el orden en que se muestran
	GrafanaURL string
	Client     *http.Client
	Timeout    time.Duration // por chequeo; 0 usa CheckTimeout
	Now        func() time.Time
	// Prometheus es la dirección de Prometheus, de donde se leen las alertas
	// activas. Si es nil, la respuesta avisa que no hay alertas configuradas.
	Prometheus *url.URL
}

// Check consulta todos los servicios en paralelo y devuelve el resultado en el
// orden de Targets, con el gateway primero.
func (c *Checker) Check(ctx context.Context) Response {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	services := make([]Service, len(c.Targets)+1)
	services[0] = Service{Name: c.Self, Instance: c.Self, Status: StatusOK}

	var (
		wg        sync.WaitGroup
		alerts    []Alert
		alertsErr string
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		alerts, alertsErr = c.alerts(ctx)
	}()
	for i, t := range c.Targets {
		wg.Add(1)
		go func(i int, t Target) {
			defer wg.Done()
			services[i+1] = c.checkOne(ctx, t)
		}(i, t)
	}
	wg.Wait()

	return Response{
		CheckedAt:   now().UTC().Format(time.RFC3339),
		GrafanaURL:  c.GrafanaURL,
		Services:    services,
		Alerts:      alerts,
		AlertsError: alertsErr,
	}
}

func (c *Checker) checkOne(ctx context.Context, t Target) Service {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = CheckTimeout
	}
	s := Service{Name: t.Name, Instance: t.Name}
	if t.Instance != nil {
		s.Instance = t.Instance()
	}
	if t.InRotation != nil {
		in := t.InRotation()
		s.InRotation = &in
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	s.Status, s.Detail = c.probe(ctx, t.URL.JoinPath("/health").String(), timeout)
	s.LatencyMs = time.Since(start).Milliseconds()
	return s
}

// humanDuration escribe el timeout como lo lee una persona: "2 s" o "300 ms".
func humanDuration(d time.Duration) string {
	if d%time.Second == 0 {
		return fmt.Sprintf("%d s", d/time.Second)
	}
	return fmt.Sprintf("%d ms", d.Milliseconds())
}

// probe hace el GET /health y lo clasifica.
func (c *Checker) probe(ctx context.Context, target string, timeout time.Duration) (status, detail string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return StatusDown, "dirección inválida"
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return StatusDown, "no respondió en " + humanDuration(timeout)
		}
		return StatusDown, "no se pudo conectar"
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		return StatusOK, ""
	case http.StatusServiceUnavailable:
		// users, planner y forum responden 503 {"status":"degraded"} cuando su
		// base no responde: el servicio está vivo, pero no puede trabajar.
		var body struct {
			Status string `json:"status"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) == nil && body.Status == StatusDegraded {
			return StatusDegraded, "la base no responde"
		}
		return StatusDown, "respondió 503"
	default:
		return StatusDown, fmt.Sprintf("respondió %d", resp.StatusCode)
	}
}

// Handler responde GET /api/admin/status. Va detrás de auth.Require y
// auth.RequireRole(admin): acá ya se sabe que quien pide es administrador.
func (c *Checker) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := c.Check(r.Context())
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(resp)
	})
}
