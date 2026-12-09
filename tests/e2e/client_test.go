package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// baseURL es el api-gateway del sistema levantado con docker compose. Los tests
// hablan sólo con él, como el frontend: no se simula ningún servicio interno.
func baseURL(t *testing.T) string {
	t.Helper()
	url := strings.TrimRight(os.Getenv("E2E_BASE_URL"), "/")
	if url == "" {
		t.Skip("E2E_BASE_URL no definida: los tests end-to-end necesitan el sistema levantado (ver tests/e2e/README.md)")
	}
	return url
}

// client es un estudiante: guarda su token y manda cada pedido por el gateway.
type client struct {
	t     *testing.T
	base  string
	token string
	http  *http.Client
}

func newClient(t *testing.T) *client {
	// 15 s: por encima del timeout de 12 s del gateway para la propuesta.
	return &client{t: t, base: baseURL(t), http: &http.Client{Timeout: 15 * time.Second}}
}

type response struct {
	Status int
	Body   []byte
	Header http.Header
}

func (r response) decode(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("respuesta no es JSON válido (%v): %s", err, r.Body)
	}
}

// maxRateLimitRetries es cuántas veces se espera y se reintenta un 429 del
// gateway. La suite registra e inicia sesión con varios estudiantes desde la
// misma IP y el cupo público es de 10 seguidos (ADR-005, control de tráfico):
// sin esperar, los últimos tests recibían 429.
const maxRateLimitRetries = 5

// do hace el pedido. Si el gateway responde 429 RATE_LIMITED, espera lo que
// dice Retry-After y lo repite: el pedido no llegó al servicio (el gateway lo
// corta antes), así que repetirlo es seguro aunque sea un POST.
func (c *client) do(method, path string, body any, headers map[string]string) response {
	c.t.Helper()
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			c.t.Fatal(err)
		}
	}
	for attempt := 0; ; attempt++ {
		res := c.send(method, path, raw, body != nil, headers)
		if res.Status != http.StatusTooManyRequests || attempt == maxRateLimitRetries {
			return res
		}
		wait := retryAfter(res.Header)
		c.t.Logf("%s %s: 429 del control de tráfico, se reintenta en %v", method, path, wait)
		time.Sleep(wait)
	}
}

func (c *client) send(method, path string, raw []byte, hasBody bool, headers map[string]string) response {
	c.t.Helper()
	var reader io.Reader
	if hasBody {
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Correlation-Id", fmt.Sprintf("e2e-%s-%d", c.t.Name(), time.Now().UnixNano()))
	if hasBody {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return response{Status: res.StatusCode, Body: out, Header: res.Header}
}

// retryAfter lee Retry-After en segundos; si no viene, espera 1 s. Nunca más
// de 10 s, para que un error no deje la suite colgada.
func retryAfter(h http.Header) time.Duration {
	secs, err := strconv.Atoi(h.Get("Retry-After"))
	if err != nil || secs < 1 {
		secs = 1
	}
	return time.Duration(min(secs, 10)) * time.Second
}

// expect hace el pedido y falla el test si el status no es el esperado.
func (c *client) expect(status int, method, path string, body any, headers map[string]string) response {
	c.t.Helper()
	res := c.do(method, path, body, headers)
	if res.Status != status {
		c.t.Fatalf("%s %s: se esperaba %d y llegó %d: %s", method, path, status, res.Status, res.Body)
	}
	return res
}
