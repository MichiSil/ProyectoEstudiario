// Command api-gateway es el punto de entrada único del frontend de Estudiario: valida el JWT, enruta cada pedido al servicio que corresponde, aplica límites de tráfico y propaga el identificador de correlación.
//
// Expone GET /health y reenvía /api/users/* a users-service, /api/planner/* a planner-service y
// /api/forum/* a forum-service,
// con logs JSON, X-Correlation-Id y trazas OpenTelemetry (ver internal/observability).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/MichiSil/ProyectoEstudiario/services/api-gateway/internal/auth"
	"github.com/MichiSil/ProyectoEstudiario/services/api-gateway/internal/observability"
	"github.com/MichiSil/ProyectoEstudiario/services/api-gateway/internal/proxy"
	"github.com/MichiSil/ProyectoEstudiario/services/api-gateway/internal/ratelimit"
	"github.com/MichiSil/ProyectoEstudiario/services/api-gateway/internal/status"
)

const (
	serviceName       = "api-gateway"
	defaultPort       = "8080"
	defaultPlannerURL = "http://localhost:8082"
	defaultUsersURL   = "http://localhost:8081"
	defaultForumURL   = "http://localhost:8083"
	// notification-service no recibe pedidos del gateway: sólo se consulta su
	// /health para el estado del sistema.
	defaultNotificationURL = "http://localhost:8084"
	defaultGrafanaURL      = "http://localhost:3000"
	// AdminStatusPath es el estado de los servicios para el administrador.
	AdminStatusPath = "/api/admin/status"
)

func main() {
	logger := observability.NewLogger(serviceName)

	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}

	plannerURL := os.Getenv("PLANNER_SERVICE_URL")
	if plannerURL == "" {
		plannerURL = defaultPlannerURL
	}
	plannerTarget, err := url.Parse(plannerURL)
	if err != nil {
		logger.Error("PLANNER_SERVICE_URL no es una URL válida", "error", err)
		os.Exit(1)
	}

	usersURL := os.Getenv("USERS_SERVICE_URL")
	if usersURL == "" {
		usersURL = defaultUsersURL
	}
	usersTarget, err := url.Parse(usersURL)
	if err != nil {
		logger.Error("USERS_SERVICE_URL no es una URL válida", "error", err)
		os.Exit(1)
	}

	// forum-service corre en varias instancias (ADR-012): FORUM_SERVICE_URLS
	// las lista separadas por comas. FORUM_SERVICE_URL sigue sirviendo para una sola.
	forumURLs := os.Getenv("FORUM_SERVICE_URLS")
	if forumURLs == "" {
		forumURLs = os.Getenv("FORUM_SERVICE_URL")
	}
	if forumURLs == "" {
		forumURLs = defaultForumURL
	}
	var forumTargets []*url.URL
	for _, raw := range strings.Split(forumURLs, ",") {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Host == "" {
			logger.Error("FORUM_SERVICE_URLS tiene una URL inválida", "url", raw)
			os.Exit(1)
		}
		forumTargets = append(forumTargets, u)
	}
	forumBalancer := proxy.NewBalancer("forum-service", forumTargets, logger)
	logger.Info("instancias de forum-service", "count", len(forumTargets))

	notificationURL := os.Getenv("NOTIFICATION_SERVICE_URL")
	if notificationURL == "" {
		notificationURL = defaultNotificationURL
	}
	notificationTarget, err := url.Parse(notificationURL)
	if err != nil || notificationTarget.Host == "" {
		logger.Error("NOTIFICATION_SERVICE_URL no es una URL válida", "url", notificationURL)
		os.Exit(1)
	}
	grafanaURL := os.Getenv("GRAFANA_PUBLIC_URL")
	if grafanaURL == "" {
		grafanaURL = defaultGrafanaURL
	}
	// Las alertas activas se leen de Prometheus. Sin PROMETHEUS_URL la pantalla
	// avisa que no están configuradas; con una URL inválida no arranca.
	var prometheusTarget *url.URL
	if raw := os.Getenv("PROMETHEUS_URL"); raw != "" {
		prometheusTarget, err = url.Parse(raw)
		if err != nil || prometheusTarget.Host == "" {
			logger.Error("PROMETHEUS_URL no es una URL válida", "url", raw)
			os.Exit(1)
		}
	}
	statusChecker := newStatusChecker(usersTarget, plannerTarget, forumBalancer, notificationTarget, grafanaURL)
	statusChecker.Prometheus = prometheusTarget

	// Los JWT los firma users-service con este secreto compartido (HS256).
	// Sin un secreto válido el gateway no arranca: nunca acepta pedidos sin validar.
	verifier, err := auth.NewVerifier(os.Getenv("JWT_SECRET"))
	if err != nil {
		logger.Error("no se puede validar el JWT", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Chequeo de salud de las instancias del foro hasta que se apague el gateway.
	go forumBalancer.Run(ctx)
	// GET /metrics en un puerto aparte, que no se publica (ADR-011).
	metricsAddr := os.Getenv("METRICS_ADDR")
	if metricsAddr == "" {
		metricsAddr = observability.DefaultMetricsAddr
	}
	go observability.ServeMetrics(ctx, metricsAddr, logger)

	shutdownTracing, err := observability.SetupTracing(ctx, serviceName)
	if err != nil {
		logger.Error("no se pudo configurar el tracing", "error", err)
		os.Exit(1)
	}

	// planner-service y users-service sólo aceptan X-User-Id si el pedido trae el secreto interno.
	planner, err := auth.WithInternalToken(os.Getenv("INTERNAL_TOKEN"), proxy.Planner(plannerTarget, logger))
	if err != nil {
		logger.Error("no se puede llamar a los servicios internos", "error", err)
		os.Exit(1)
	}
	users, err := auth.WithInternalToken(os.Getenv("INTERNAL_TOKEN"), proxy.Users(usersTarget, logger))
	if err != nil {
		logger.Error("no se puede llamar a los servicios internos", "error", err)
		os.Exit(1)
	}

	forum, err := auth.WithInternalToken(os.Getenv("INTERNAL_TOKEN"), proxy.Forum(forumBalancer, logger))
	if err != nil {
		logger.Error("no se puede llamar a los servicios internos", "error", err)
		os.Exit(1)
	}

	// Control de tráfico: cupo por usuario en las rutas con JWT y por IP en
	// registrarse e iniciar sesión. Configurable para las pruebas de carga.
	limits := limiters{
		user:   ratelimit.New(ratelimit.FromEnv(os.Getenv("RATE_LIMIT_USER_PER_MIN"), ratelimit.DefaultUser)),
		public: ratelimit.New(ratelimit.FromEnv(os.Getenv("RATE_LIMIT_PUBLIC_PER_MIN"), ratelimit.DefaultPublic)),
	}
	router := newRouter(verifier, logger, limits, planner, users, forum, statusChecker.Handler())

	// Timeouts del servidor según el ADR-005: un cliente lento no retiene conexiones indefinidamente.
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           observability.Middleware(serviceName, logger, router),
		ReadHeaderTimeout: 5 * time.Second,
		// 25 s: subir un PDF de 10 MB al foro puede tardar hasta 20 s (ADR-005).
		ReadTimeout:  25 * time.Second,
		WriteTimeout: 25 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		logger.Info("servidor iniciado", "port", port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("el servidor se detuvo por un error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("apagando el servidor")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("no se pudo apagar el servidor de forma ordenada", "error", err)
		os.Exit(1)
	}
	if err := shutdownTracing(shutdownCtx); err != nil {
		logger.Error("no se pudieron enviar las últimas trazas", "error", err)
	}
	logger.Info("servidor detenido")
}

// limiters son los dos cupos del control de tráfico.
type limiters struct{ user, public *ratelimit.Limiter }

// newRouter arma las rutas. Registrarse e iniciar sesión son públicos (todavía
// no hay token) y tienen un cupo por IP; el resto de /api/users/* y todo
// /api/planner/* exigen un JWT válido, igual que /api/forum/*, y tienen un
// cupo por usuario, que se aplica después de validar el token. En las rutas
// públicas igual se descarta la identidad que mande el cliente.
//
// GET /api/admin/status (estado de los servicios) exige además el rol admin:
// un estudiante recibe 403. Pasa por el mismo cupo por usuario.
func newRouter(verifier *auth.Verifier, logger *slog.Logger, limits limiters, planner, users, forum, adminStatus http.Handler) http.Handler {
	public := func(next http.Handler) http.Handler {
		return auth.StripIdentity(limits.public.Middleware("publico", ratelimit.ByClientIP, logger, next))
	}
	private := func(next http.Handler) http.Handler {
		return auth.Require(verifier, logger, limits.user.Middleware("usuario", ratelimit.ByHeader(auth.UserIDHeader), logger, next))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth)
	mux.Handle("POST "+proxy.UsersPrefix+"/register", public(users))
	mux.Handle("POST "+proxy.UsersPrefix+"/login", public(users))
	mux.Handle(proxy.UsersPrefix+"/", private(users))
	mux.Handle(proxy.PlannerPrefix+"/", private(planner))
	mux.Handle(proxy.ForumPrefix+"/", private(forum))
	mux.Handle("GET "+AdminStatusPath, private(auth.RequireRole(auth.RoleAdmin, adminStatus)))
	return mux
}

// newStatusChecker arma la consulta del estado de los servicios, en el orden en
// que se muestran: users, planner, cada instancia de forum-service (con su
// estado en la rotación) y notification-service.
func newStatusChecker(users, planner *url.URL, forum *proxy.Balancer, notification *url.URL, grafanaURL string) *status.Checker {
	targets := []status.Target{
		{Name: "users-service", URL: users},
		{Name: "planner-service", URL: planner},
	}
	for _, inst := range forum.Instances {
		targets = append(targets, status.Target{
			Name:       forum.Service,
			URL:        inst.URL,
			Instance:   inst.Label,
			InRotation: inst.Healthy,
		})
	}
	targets = append(targets, status.Target{Name: "notification-service", URL: notification})
	return &status.Checker{
		Self:       serviceName,
		Targets:    targets,
		GrafanaURL: grafanaURL,
		// otelhttp: cada chequeo queda como span de la traza del pedido.
		Client: &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport)},
	}
}

type healthResponse struct {
	Status  string `json:"status"`
	Service string `json:"service"`
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(healthResponse{Status: "ok", Service: serviceName})
}
