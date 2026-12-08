// Command forum-service administra el foro de resúmenes: publicación,
// moderación, calificaciones y búsqueda (SPEC 7), y expone la capacidad de
// registro y consulta de documentos para otros grupos (SPEC 11.1, ADR-014).
// Está organizado por capas: controller → service → repository (ADR-002).
//
// Con el argumento "reindex" no levanta el servidor: vacía el índice de Solr y
// lo vuelve a armar desde MongoDB, y termina (ADR-006, 4).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/apikey"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/broker"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/cache"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/cached"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/cleanup"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/consumer"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/controller"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/observability"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/ratelimit"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/relay"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/repository"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/search"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/service"
	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/storage"
)

const serviceName = "forum-service"

// optionalDuration lee una duración (por ejemplo "2m"); vacía es 0.
func optionalDuration(key string) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s: %q no es una duración válida (por ejemplo 2m o 30s)", key, v)
	}
	return d, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	logger := observability.NewLogger(serviceName, env("INSTANCE", env("HOSTNAME", "local")))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("el servicio terminó con error", "error", err.Error())
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	shutdownTracing, err := observability.SetupTracing(ctx, serviceName)
	if err != nil {
		return err
	}
	defer shutdownTracing(context.Background()) //nolint:errcheck

	// Secreto compartido con el api-gateway: sin él, la API del foro no acepta
	// la identidad de X-User-Id.
	internalToken := os.Getenv("INTERNAL_TOKEN")
	if len(internalToken) < 32 {
		return errors.New("INTERNAL_TOKEN falta o tiene menos de 32 caracteres")
	}

	// API keys de los sistemas que consumen la capacidad (ADR-014): sólo sus hashes.
	keys, err := apikey.Parse(os.Getenv("FORUM_API_KEYS"))
	if err != nil {
		return err
	}
	logger.Info("API keys de la capacidad configuradas", "count", keys.Len())

	mongoURI := os.Getenv("MONGO_URI")
	if mongoURI == "" {
		return errors.New("falta la variable MONGO_URI")
	}
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	if err != nil {
		return err
	}
	defer client.Disconnect(context.Background()) //nolint:errcheck
	db := client.Database("forum")
	repo := repository.New(db)
	if err := retry(ctx, logger, "MongoDB", repo.Ping); err != nil {
		return err
	}
	if err := repo.EnsureIndexes(ctx); err != nil {
		return err
	}

	files, err := storage.NewMinIO(env("MINIO_ENDPOINT", "localhost:9000"), os.Getenv("MINIO_ACCESS_KEY"),
		os.Getenv("MINIO_SECRET_KEY"), env("MINIO_BUCKET", "summaries"), os.Getenv("MINIO_SECURE") == "true")
	if err != nil {
		return err
	}
	if err := retry(ctx, logger, "MinIO", files.Ping); err != nil {
		return err
	}
	// Bucket público: los PDF de los documentos de un source externo, que se
	// entregan sin autenticación en /v1/public/documents/{id}/file (ADR-014).
	publicFiles, err := storage.NewMinIO(env("MINIO_ENDPOINT", "localhost:9000"), os.Getenv("MINIO_ACCESS_KEY"),
		os.Getenv("MINIO_SECRET_KEY"), env("MINIO_PUBLIC_BUCKET", "public-documents"), os.Getenv("MINIO_SECURE") == "true")
	if err != nil {
		return err
	}
	if err := retry(ctx, logger, "MinIO (bucket público)", publicFiles.Ping); err != nil {
		return err
	}

	// Caché de lectura del foro (ADR-007): Memcached en docker compose; la nula
	// (none) para medir sin caché; la local para desarrollar sin contenedores.
	forumCache, err := cache.New(env("CACHE_PROVIDER", "none"), os.Getenv("MEMCACHED_ADDR"))
	if err != nil {
		return err
	}
	logger.Info("caché del foro elegida", "provider", forumCache.Name())
	// El envoltorio de caché va entre el service y el repositorio (cache-aside,
	// ADR-002). Los aciertos y fallos se registran en Prometheus y se resumen
	// en los logs cada minuto.
	cacheMetrics := &cached.Metrics{}
	prometheus.MustRegister(cacheMetrics)
	go cacheMetrics.Log(ctx, logger, forumCache.Name(), time.Minute)
	cachedRepo := &cached.Repository{Repository: repo, Cache: forumCache, Metrics: cacheMetrics, Logger: logger}
	// La vigencia se puede cambiar sin recompilar, para medir otros valores
	// (ADR-007, actualización del 2026-12-07).
	if cachedRepo.TTLDetail, err = optionalDuration("CACHE_DETAIL_TTL"); err != nil {
		return err
	}
	if cachedRepo.TTLList, err = optionalDuration("CACHE_LIST_TTL"); err != nil {
		return err
	}
	logger.Info("vigencia de la caché del foro", "detail", cachedRepo.DetailTTLValue().String(), "list", cachedRepo.ListTTLValue().String())

	// Búsqueda sobre Solr (ADR-006), con el indexador corriendo aparte. Sin
	// SOLR_URL (por ejemplo, al probar sin Docker) se usa la de MongoDB.
	var summarySearch service.SummarySearch = repository.NewSearch(db)
	if solrURL := os.Getenv("SOLR_URL"); solrURL != "" {
		solr := search.NewSolr(solrURL)
		reconcileEvery, err := durationEnv("FORUM_SEARCH_RECONCILE_INTERVAL", search.DefaultReconcileInterval)
		if err != nil {
			return err
		}
		indexer := &search.Indexer{Solr: solr, Source: repo, Logger: logger, ReconcileInterval: reconcileEvery,
			// Cuando Solr ya muestra el cambio (CommitWithin), el listado
			// cacheado se invalida otra vez (ver cached.Repository.InvalidateList).
			Changed: func(ctx context.Context) {
				time.AfterFunc(search.CommitWithin, func() { cachedRepo.InvalidateList(context.WithoutCancel(ctx)) })
			}}
		if len(os.Args) > 1 && os.Args[1] == "reindex" {
			started := time.Now()
			n, err := indexer.Rebuild(ctx)
			if err != nil {
				return err
			}
			logger.Info("índice reconstruido", "documents", n, "durationMs", time.Since(started).Milliseconds())
			return nil
		}
		// Si Solr no está, el listado sin texto se lee de MongoDB (ADR-006):
		// la página principal del foro no depende del índice.
		summarySearch = &search.ListFallback{
			Primary:  &search.SolrSearch{Solr: solr, Loader: repo},
			Fallback: summarySearch, // la búsqueda sobre MongoDB
			Logger:   logger,
		}
		// El índice se pone al día por eventos: el indexador consume la cola
		// forum.search-indexer (summary.approved, summary.deleted y
		// summary.rated). La reconciliación de indexer.Run queda como red de
		// seguridad, al arrancar y cada reconcileEvery (ADR-006, actualización
		// del 2026-12-07).
		go indexer.Run(ctx)
		if amqpURL := os.Getenv("RABBITMQ_URL"); amqpURL != "" {
			go (&broker.Consumer{
				URL:     amqpURL,
				Handler: &consumer.SearchIndex{Indexer: indexer, Logger: logger},
				Logger:  logger,
				Queue:   broker.SearchIndexQueue, RetryQueue: broker.SearchIndexRetryQueue, DLQ: broker.SearchIndexDLQ,
				// No toma mensajes hasta que el esquema esté aplicado y Solr responda.
				Ready: indexer.Ready,
			}).Run(ctx)
		} else {
			logger.Warn("sin RABBITMQ_URL: el índice de Solr sólo se pone al día con la reconciliación")
		}
		logger.Info("búsqueda sobre Solr", "url", solrURL, "reconcileIntervalMs", reconcileEvery.Milliseconds())
	} else if len(os.Args) > 1 && os.Args[1] == "reindex" {
		return errors.New("reindex necesita SOLR_URL")
	} else {
		logger.Warn("sin SOLR_URL: la búsqueda usa MongoDB")
	}
	svc := &service.Service{Repo: cachedRepo, Search: &cached.Search{Next: summarySearch, Repo: cachedRepo}, Files: files, PublicFiles: publicFiles}

	// Limpieza periódica de PDF huérfanos en los dos buckets de MinIO (ADR-003).
	cleanInterval, err := durationEnv("FORUM_CLEANUP_INTERVAL", cleanup.DefaultInterval)
	if err != nil {
		return err
	}
	cleanMinAge, err := durationEnv("FORUM_CLEANUP_MIN_AGE", cleanup.DefaultMinAge)
	if err != nil {
		return err
	}
	go (&cleanup.Cleaner{Buckets: []cleanup.Files{files, publicFiles}, Docs: repo, Logger: logger, Interval: cleanInterval, MinAge: cleanMinAge}).Run(ctx)
	logger.Info("limpieza de PDF huérfanos programada", "intervalMs", cleanInterval.Milliseconds(), "minAgeMs", cleanMinAge.Milliseconds())

	// Relay del outbox a RabbitMQ (ADR-005, 3.3). Corre aparte: si el broker
	// está caído, la moderación sigue y los eventos esperan en el outbox (RN-33).
	if amqpURL := os.Getenv("RABBITMQ_URL"); amqpURL != "" {
		publisher := &relay.RabbitMQ{URL: amqpURL, Exchange: relay.Exchange}
		defer publisher.Close()
		go (&relay.Relay{Outbox: repo, Publisher: publisher, Logger: logger}).Run(ctx)
		logger.Info("relay del outbox a RabbitMQ iniciado", "exchange", relay.Exchange)
	} else {
		logger.Warn("sin RABBITMQ_URL: los eventos del outbox no se publican")
	}

	// GET /metrics en un puerto aparte, que no se publica (ADR-011).
	go observability.ServeMetrics(ctx, env("METRICS_ADDR", observability.DefaultMetricsAddr), logger)

	mux := http.NewServeMux()
	mux.Handle("GET /health", controller.Health(repo))
	forum := &controller.Forum{Svc: svc, DB: repo, Logger: logger, InternalToken: internalToken}
	forum.Register(mux)
	v1 := &controller.V1{Svc: svc, Keys: keys, Limiter: ratelimit.New(), Logger: logger}
	v1.Register(mux)

	srv := &http.Server{
		Addr:              ":" + env("PORT", "8083"),
		Handler:           withInstance(env("INSTANCE", env("HOSTNAME", "local")), observability.Middleware(serviceName, logger, mux)),
		ReadHeaderTimeout: 5 * time.Second,
		// Subir un PDF de 10 MB puede tardar más que una lectura común (ADR-005: 20 s en el gateway).
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	logger.Info("forum-service escuchando", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// durationEnv lee una duración de una variable de entorno (por ejemplo "1h" o
// "30s"), con un valor por defecto si no está.
func durationEnv(key string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s tiene que ser una duración como 1h o 30s: %q", key, v)
	}
	return d, nil
}

// retry espera a que una dependencia responda, con espera exponencial, como
// planner-service y users-service con PostgreSQL.
func retry(ctx context.Context, logger *slog.Logger, name string, ping func(context.Context) error) error {
	wait := time.Second
	for attempt := 1; ; attempt++ {
		err := ping(ctx)
		if err == nil {
			return nil
		}
		if attempt == 6 {
			return err
		}
		logger.Warn(name+" no disponible, reintentando", "attempt", attempt, "waitMs", wait.Milliseconds(), "error", err.Error())
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
		wait *= 2
	}
}

// withInstance agrega a cada respuesta el nombre de la instancia que la
// atendió. El api-gateway lo devuelve en X-Served-By, así se ve el reparto
// entre las dos instancias (ADR-012).
func withInstance(instance string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Instance", instance)
		next.ServeHTTP(w, r)
	})
}
