package status

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"
)

// Estados de una alerta, como los informa Prometheus.
const (
	AlertFiring  = "firing"  // la condición se cumple hace más que su "for": está disparada
	AlertPending = "pending" // la condición se cumple, pero todavía no pasó su "for"
)

// Alert es una alerta activa de Prometheus, con lo que necesita la pantalla.
type Alert struct {
	Name        string `json:"name"`
	Severity    string `json:"severity"`
	State       string `json:"state"`
	Since       string `json:"since"`
	Summary     string `json:"summary,omitempty"`
	Description string `json:"description,omitempty"`
}

// promAlerts es la parte que se usa de GET /api/v1/alerts de Prometheus.
type promAlerts struct {
	Status string `json:"status"`
	Data   struct {
		Alerts []struct {
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
			State       string            `json:"state"`
			ActiveAt    time.Time         `json:"activeAt"`
		} `json:"alerts"`
	} `json:"data"`
}

// alerts lee las alertas activas de Prometheus (las reglas de
// deploy/prometheus/alerts.yml). Si Prometheus no responde, devuelve una lista
// vacía y el motivo: las alertas no son el estado de los servicios, así que su
// falla no cambia lo demás.
func (c *Checker) alerts(ctx context.Context) ([]Alert, string) {
	if c.Prometheus == nil {
		return []Alert{}, "las alertas no están configuradas (falta PROMETHEUS_URL)"
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = CheckTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Prometheus.JoinPath("/api/v1/alerts").String(), nil)
	if err != nil {
		return []Alert{}, "dirección de Prometheus inválida"
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return []Alert{}, "Prometheus no respondió en " + humanDuration(timeout)
		}
		return []Alert{}, "no se pudo conectar con Prometheus"
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return []Alert{}, fmt.Sprintf("Prometheus respondió %d", resp.StatusCode)
	}
	var body promAlerts
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil || body.Status != "success" {
		return []Alert{}, "Prometheus respondió algo que no se entiende"
	}

	out := make([]Alert, 0, len(body.Data.Alerts))
	for _, a := range body.Data.Alerts {
		if a.State != AlertFiring && a.State != AlertPending {
			continue
		}
		out = append(out, Alert{
			Name:        a.Labels["alertname"],
			Severity:    a.Labels["severity"],
			State:       a.State,
			Since:       a.ActiveAt.UTC().Format(time.RFC3339),
			Summary:     a.Annotations["summary"],
			Description: a.Annotations["description"],
		})
	}
	// Primero las disparadas, después las críticas, después las más viejas.
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].State == AlertFiring) != (out[j].State == AlertFiring) {
			return out[i].State == AlertFiring
		}
		if (out[i].Severity == "critical") != (out[j].Severity == "critical") {
			return out[i].Severity == "critical"
		}
		if out[i].Since != out[j].Since {
			return out[i].Since < out[j].Since
		}
		return out[i].Name < out[j].Name
	})
	return out, ""
}
