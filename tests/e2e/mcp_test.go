package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tests del agente por MCP (SPEC 10.1) contra el sistema levantado: un cliente
// MCP real se conecta a /api/planner/mcp por el api-gateway, con el JWT del
// estudiante, igual que el agente de services/planner-service/cmd/agente.

// agenteMCP abre una sesión MCP en nombre del estudiante del cliente.
func agenteMCP(t *testing.T, c *client) *mcp.ClientSession {
	t.Helper()
	transport := &mcp.StreamableClientTransport{
		Endpoint:             c.base + "/api/planner/mcp",
		HTTPClient:           &http.Client{Timeout: 15 * time.Second, Transport: conToken{token: c.token}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "agente-e2e", Version: "1"}, nil).Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("conectar por MCP: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

type conToken struct{ token string }

func (c conToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func herramienta(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if out != nil && !res.IsError {
		raw, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s: respuesta inesperada %s", name, raw)
		}
	}
	return res
}

// El agente consulta las materias y los exámenes del estudiante y propone un
// plan. La propuesta no reserva nada: el estudiante la confirma desde la app
// (RN-37, RN-08).
func TestAgenteMCP_ConsultaYPropone(t *testing.T) {
	c, _ := estudiante(t)
	ex := materiaExamenYDisponibilidad(t, c, "Física II", 10)
	cs := agenteMCP(t, c)

	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"listar_materias", "listar_examenes", "proponer_plan"} {
		if !names[want] {
			t.Errorf("falta la herramienta %s (hay %v)", want, names)
		}
	}
	if len(names) != 3 {
		t.Errorf("se esperaban sólo las 3 herramientas del SPEC (ninguna confirma), hay %v", names)
	}

	var materias struct {
		Materias []struct {
			Nombre string `json:"nombre"`
		} `json:"materias"`
	}
	herramienta(t, cs, "listar_materias", nil, &materias)
	if len(materias.Materias) != 1 || materias.Materias[0].Nombre != "Física II" {
		t.Fatalf("listar_materias = %+v", materias)
	}

	var examenes struct {
		Examenes []struct {
			ID      string `json:"id"`
			Materia string `json:"materia"`
		} `json:"examenes"`
	}
	herramienta(t, cs, "listar_examenes", nil, &examenes)
	if len(examenes.Examenes) != 1 || examenes.Examenes[0].ID != ex.ID || examenes.Examenes[0].Materia != "Física II" {
		t.Fatalf("listar_examenes = %+v, se esperaba el examen %s", examenes, ex.ID)
	}

	var prop struct {
		PlanID   string            `json:"planId"`
		Estado   string            `json:"estado"`
		Sesiones []json.RawMessage `json:"sesiones"`
	}
	if res := herramienta(t, cs, "proponer_plan", map[string]any{"examenId": ex.ID}, &prop); res.IsError {
		t.Fatalf("proponer_plan devolvió un error: %+v", res.Content)
	}
	if prop.PlanID == "" || prop.Estado != "propuesto" || len(prop.Sesiones) == 0 {
		t.Fatalf("proponer_plan = %+v, se esperaba una propuesta con sesiones", prop)
	}
	// Nada quedó reservado: el calendario sigue vacío hasta que el estudiante confirme.
	if s := sesiones(t, c); len(s) != 0 {
		t.Fatalf("la propuesta del agente reservó %d sesiones; tiene que confirmarla el estudiante", len(s))
	}
	// El estudiante la confirma desde la app (la API, como el frontend).
	var conf confirmation
	c.expect(http.StatusOK, "POST", "/api/planner/plans/"+prop.PlanID+"/confirm", nil,
		map[string]string{"Idempotency-Key": "e2e-mcp-" + prop.PlanID}).decode(t, &conf)
	if conf.Status != "confirmado" || len(sesiones(t, c)) == 0 {
		t.Fatalf("confirmar la propuesta del agente = %+v", conf)
	}
}

// El agente sólo ve los datos del estudiante del token (RN-36).
func TestAgenteMCP_SoloVeAlEstudianteDelToken(t *testing.T) {
	a, _ := estudiante(t)
	ex := materiaExamenYDisponibilidad(t, a, "Química", 12)

	b, _ := estudiante(t)
	cs := agenteMCP(t, b)
	var examenes struct {
		Examenes []json.RawMessage `json:"examenes"`
	}
	herramienta(t, cs, "listar_examenes", nil, &examenes)
	if len(examenes.Examenes) != 0 {
		t.Fatalf("el agente de otro estudiante ve %d exámenes ajenos", len(examenes.Examenes))
	}
	if res := herramienta(t, cs, "proponer_plan", map[string]any{"examenId": ex.ID}, nil); !res.IsError {
		t.Fatal("el agente de otro estudiante pudo proponer un plan para un examen ajeno")
	}
}

// Sin JWT, el gateway no deja conectar al agente.
func TestAgenteMCP_SinTokenRechaza(t *testing.T) {
	c := newClient(t)
	transport := &mcp.StreamableClientTransport{
		Endpoint:             c.base + "/api/planner/mcp",
		HTTPClient:           &http.Client{Timeout: 15 * time.Second},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	if cs, err := mcp.NewClient(&mcp.Implementation{Name: "agente-e2e", Version: "1"}, nil).Connect(context.Background(), transport, nil); err == nil {
		_ = cs.Close()
		t.Fatal("el agente se conectó sin JWT")
	}
}
