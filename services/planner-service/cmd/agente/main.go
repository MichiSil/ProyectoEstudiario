// Command agente es un agente de IA que opera Estudiario por MCP (SPEC 10.1).
//
// Se conecta al servidor MCP de planner-service a través del api-gateway, con
// el JWT del estudiante (igual que el frontend), le pide al modelo de IA del
// proyecto (AI_BASE_URL, AI_MODEL y AI_API_KEY, una API compatible con OpenAI
// como Groq) que resuelva el pedido, y ejecuta por MCP las herramientas que el
// modelo elige. Cada llamada se muestra en la salida de errores.
//
// El agente propone pero nunca confirma (RN-37): el servidor no tiene
// herramienta para confirmar, y sólo ve los datos del estudiante del token
// (RN-36).
//
//	ESTUDIARIO_EMAIL=ana@example.com ESTUDIARIO_PASSWORD=... \
//	AI_API_KEY=... go run ./cmd/agente "Proponeme un plan para mi próximo examen"
//
// Variables: ESTUDIARIO_URL (por defecto http://localhost:8080), y
// ESTUDIARIO_TOKEN o ESTUDIARIO_EMAIL + ESTUDIARIO_PASSWORD. AI_BASE_URL y
// AI_MODEL tienen los mismos valores por defecto que planner-service.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxTurnos acota las vueltas modelo → herramientas → modelo.
const maxTurnos = 8

const instrucciones = `Sos el asistente de estudio de Estudiario. Respondé en español rioplatense, breve.
Usá las herramientas para consultar las materias y los exámenes del estudiante y para proponer planes.
Nunca inventes datos que no devolvieron las herramientas.
Vos sólo proponés: el plan queda propuesto y el estudiante lo confirma desde la app. Decíselo al final.`

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "agente:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	pedido := strings.TrimSpace(strings.Join(args, " "))
	if pedido == "" {
		pedido = "¿Qué exámenes tengo? Proponeme un plan para el más cercano."
	}
	base := strings.TrimRight(env("ESTUDIARIO_URL", "http://localhost:8080"), "/")
	ia := modelo{
		url:   strings.TrimRight(env("AI_BASE_URL", "https://api.groq.com/openai/v1"), "/"),
		model: env("AI_MODEL", "openai/gpt-oss-120b"),
		key:   os.Getenv("AI_API_KEY"),
		http:  &http.Client{Timeout: 60 * time.Second},
	}
	if ia.key == "" {
		return errors.New("falta AI_API_KEY")
	}
	token, err := tokenDelEstudiante(ctx, base)
	if err != nil {
		return err
	}

	sesion, err := conectar(ctx, base, token)
	if err != nil {
		return err
	}
	defer sesion.Close()
	herramientas, err := sesion.ListTools(ctx, nil)
	if err != nil {
		return fmt.Errorf("listar herramientas: %w", err)
	}
	var nombres []string
	for _, h := range herramientas.Tools {
		nombres = append(nombres, h.Name)
	}
	fmt.Fprintf(os.Stderr, "conectado por MCP a %s/api/planner/mcp · herramientas: %s\n", base, strings.Join(nombres, ", "))

	respuesta, err := conversar(ctx, ia, sesion, herramientas.Tools, pedido)
	if err != nil {
		return err
	}
	fmt.Println(respuesta)
	return nil
}

// conectar abre la sesión MCP por el gateway, con el JWT en cada pedido.
func conectar(ctx context.Context, base, token string) (*mcp.ClientSession, error) {
	transport := &mcp.StreamableClientTransport{
		Endpoint:             base + "/api/planner/mcp",
		HTTPClient:           &http.Client{Timeout: 30 * time.Second, Transport: conToken{token: token}},
		DisableStandaloneSSE: true, // sólo pedido y respuesta: el servidor no avisa nada por su cuenta
	}
	cliente := mcp.NewClient(&mcp.Implementation{Name: "estudiario-agente", Version: "1.0.0"}, nil)
	sesion, err := cliente.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("conectar por MCP: %w", err)
	}
	return sesion, nil
}

type conToken struct{ token string }

func (c conToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+c.token)
	return http.DefaultTransport.RoundTrip(r)
}

// conversar es el ciclo del agente: el modelo pide herramientas, se ejecutan
// por MCP y se le devuelven los resultados, hasta que responde con texto.
func conversar(ctx context.Context, ia modelo, sesion *mcp.ClientSession, tools []*mcp.Tool, pedido string) (string, error) {
	var funciones []map[string]any
	for _, t := range tools {
		funciones = append(funciones, map[string]any{
			"type":     "function",
			"function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.InputSchema},
		})
	}
	mensajes := []mensaje{
		{Role: "system", Content: instrucciones + "\nHoy es " + time.Now().Format("Monday 2006-01-02") + "."},
		{Role: "user", Content: pedido},
	}
	for range maxTurnos {
		m, err := ia.completar(ctx, mensajes, funciones)
		if err != nil {
			return "", err
		}
		mensajes = append(mensajes, m)
		if len(m.ToolCalls) == 0 {
			return m.Content, nil
		}
		for _, call := range m.ToolCalls {
			fmt.Fprintf(os.Stderr, "→ %s %s\n", call.Function.Name, call.Function.Arguments)
			mensajes = append(mensajes, mensaje{Role: "tool", ToolCallID: call.ID, Content: ejecutar(ctx, sesion, call)})
		}
	}
	return "", fmt.Errorf("el modelo no terminó en %d vueltas", maxTurnos)
}

// ejecutar llama la herramienta por MCP y devuelve el resultado como texto
// para el modelo. Un error también vuelve al modelo, para que lo explique.
func ejecutar(ctx context.Context, sesion *mcp.ClientSession, call toolCall) string {
	var args map[string]any
	if call.Function.Arguments != "" {
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			return "error: argumentos inválidos: " + err.Error()
		}
	}
	res, err := sesion.CallTool(ctx, &mcp.CallToolParams{Name: call.Function.Name, Arguments: args})
	if err != nil {
		return "error: " + err.Error()
	}
	var b strings.Builder
	if res.IsError {
		b.WriteString("error: ")
	}
	if res.StructuredContent != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		b.Write(raw)
		return b.String()
	}
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

// ---------- Modelo (API compatible con OpenAI) ----------

type modelo struct {
	url, model, key string
	http            *http.Client
}

type mensaje struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func (m modelo) completar(ctx context.Context, mensajes []mensaje, funciones []map[string]any) (mensaje, error) {
	body, _ := json.Marshal(map[string]any{
		"model": m.model, "messages": mensajes, "tools": funciones, "temperature": 0.2,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return mensaje{}, err
	}
	req.Header.Set("Authorization", "Bearer "+m.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.http.Do(req)
	if err != nil {
		return mensaje{}, fmt.Errorf("modelo de IA: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return mensaje{}, fmt.Errorf("modelo de IA: %s: %.300s", resp.Status, raw)
	}
	var out struct {
		Choices []struct {
			Message mensaje `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Choices) == 0 {
		return mensaje{}, fmt.Errorf("modelo de IA: respuesta inesperada: %.300s", raw)
	}
	return out.Choices[0].Message, nil
}

// ---------- Estudiante ----------

// tokenDelEstudiante usa ESTUDIARIO_TOKEN, o inicia sesión con el mail y la
// contraseña, como el frontend.
func tokenDelEstudiante(ctx context.Context, base string) (string, error) {
	if t := os.Getenv("ESTUDIARIO_TOKEN"); t != "" {
		return t, nil
	}
	email, pass := os.Getenv("ESTUDIARIO_EMAIL"), os.Getenv("ESTUDIARIO_PASSWORD")
	if email == "" || pass == "" {
		return "", errors.New("falta ESTUDIARIO_TOKEN, o ESTUDIARIO_EMAIL y ESTUDIARIO_PASSWORD")
	}
	body, _ := json.Marshal(map[string]string{"email": email, "password": pass})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/users/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("iniciar sesión: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("iniciar sesión: %s", resp.Status)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Token == "" {
		return "", errors.New("iniciar sesión: respuesta sin token")
	}
	return out.Token, nil
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
