package search

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/MichiSil/ProyectoEstudiario/services/forum-service/internal/model"
)

// Source es lo que el indexador lee de MongoDB.
type Source interface {
	// GetMany devuelve los resúmenes con esos ids, en cualquier estado.
	GetMany(ctx context.Context, ids []string) ([]model.Summary, error)
	// EachApproved recorre todos los resúmenes aprobados.
	EachApproved(ctx context.Context, fn func(model.Summary) error) error
}

// DefaultReconcileInterval es cada cuánto se compara todo MongoDB con todo el
// índice (ADR-006, actualización del 2026-12-07). Es la red de seguridad: lo
// normal es que cada cambio llegue por la cola forum.search-indexer en segundos.
const DefaultReconcileInterval = 15 * time.Minute

const batch = 200

// Indexer mantiene el core summaries igual a MongoDB:
//
//   - Index pone al día un resumen: lo llama el consumidor de la cola
//     forum.search-indexer por cada summary.approved, summary.deleted o
//     summary.rated (internal/consumer);
//   - Run aplica el esquema y reconcilia todo al arrancar y cada
//     ReconcileInterval, por si algo se escapó (un mensaje en la DLQ, un
//     cambio hecho a mano en MongoDB).
//
// Nunca usa datos del evento: siempre indexa el estado actual del resumen, así
// que procesar dos veces lo mismo, o en otro orden, deja el índice igual. Con
// dos instancias de forum-service consumiendo la misma cola el resultado es
// el mismo.
type Indexer struct {
	Solr              *Solr
	Source            Source
	Logger            *slog.Logger
	ReconcileInterval time.Duration
	// Changed, si no es nil, se llama después de agregar o sacar un resumen
	// del índice (la usa la caché del listado).
	Changed func(ctx context.Context)

	schemaReady atomic.Bool
}

// Ready dice si se puede indexar: el esquema ya se aplicó y Solr responde. El
// consumidor de la cola no toma mensajes mientras devuelva error.
func (ix *Indexer) Ready(ctx context.Context) error {
	if !ix.schemaReady.Load() {
		return fmt.Errorf("%w: el esquema todavía no se aplicó", ErrUnavailable)
	}
	return ix.Solr.Ping(ctx)
}

// Run aplica el esquema y reconcilia hasta que se cancele ctx. Si Solr no
// está, espera y reintenta sin frenar el resto del servicio: mientras tanto
// la búsqueda responde 503 y el foro sigue andando (ADR-010).
func (ix *Indexer) Run(ctx context.Context) {
	every := ix.ReconcileInterval
	if every <= 0 {
		every = DefaultReconcileInterval
	}

	wait := time.Second
	for {
		err := ix.Solr.EnsureSchema(ctx)
		if err == nil {
			break
		}
		ix.Logger.Warn("Solr no disponible para aplicar el esquema, reintentando", "waitMs", wait.Milliseconds(), "error", err.Error())
		if !sleep(ctx, wait) {
			return
		}
		wait = min(wait*2, 30*time.Second)
	}
	ix.schemaReady.Store(true)
	ix.Logger.Info("esquema de Solr aplicado")

	// Al arrancar, una reconciliación completa pone al día lo que pasó
	// mientras el servicio estuvo apagado. Si falla, se reintenta en un minuto
	// y no recién en el próximo intervalo.
	for {
		next := every
		if err := ix.Reconcile(ctx); err != nil {
			ix.Logger.Warn("falló la reconciliación del índice", "error", err.Error())
			next = min(time.Minute, every)
		}
		if !sleep(ctx, next) {
			return
		}
	}
}

// Result es lo que hizo Index con un resumen.
type Result int

const (
	Indexed Result = iota // estaba aprobado: se agregó o reemplazó en Solr
	Removed               // no estaba aprobado o no existía: se borró del índice
)

// Index pone en Solr el estado actual de un resumen: si en MongoDB está
// aprobado lo agrega o lo reemplaza; si no está aprobado o ya no existe, lo
// borra (borrar algo que no está no es un error). Es idempotente.
//
// Si no puede leer MongoDB o escribir en Solr devuelve el error (con
// ErrUnavailable si Solr no respondió) y no llama a Changed.
func (ix *Indexer) Index(ctx context.Context, summaryID string) (Result, error) {
	docs, err := ix.Source.GetMany(ctx, []string{summaryID})
	if err != nil {
		return 0, fmt.Errorf("leer el resumen %s de MongoDB: %w", summaryID, err)
	}
	result := Removed
	if len(docs) == 1 && docs[0].Status == model.StatusApproved {
		result = Indexed
		err = ix.Solr.Upsert(ctx, []Doc{ToDoc(docs[0])})
	} else {
		err = ix.Solr.Delete(ctx, []string{summaryID})
	}
	if err != nil {
		return 0, err
	}
	if ix.Changed != nil {
		ix.Changed(ctx)
	}
	return result, nil
}

// Reconcile compara MongoDB con el índice y corrige las diferencias. Devuelve
// error sin corregir nada si no puede leer alguno de los dos.
func (ix *Indexer) Reconcile(ctx context.Context) error {
	indexed, err := ix.Solr.All(ctx)
	if err != nil {
		return err
	}
	var added, updated int
	var pending []Doc
	err = ix.Source.EachApproved(ctx, func(s model.Summary) error {
		hit, ok := indexed[s.ID]
		delete(indexed, s.ID)
		switch {
		case !ok:
			added++
		case hit.RatingCount != s.Rating.Count || float32(hit.RatingAvg) != float32(s.Rating.Average):
			// Un summary.rated que se perdió (por ejemplo, en la DLQ).
			updated++
		default:
			return nil
		}
		pending = append(pending, ToDoc(s))
		if len(pending) >= batch {
			err := ix.Solr.Upsert(ctx, pending)
			pending = pending[:0]
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := ix.Solr.Upsert(ctx, pending); err != nil {
		return err
	}
	// Lo que quedó en el índice ya no está aprobado en MongoDB.
	stale := make([]string, 0, len(indexed))
	for id := range indexed {
		stale = append(stale, id)
	}
	if err := ix.Solr.Delete(ctx, stale); err != nil {
		return err
	}
	// Si corrigió algo, algún evento se perdió o llegó a la DLQ: el log lo muestra.
	ix.Logger.Info("índice reconciliado", "added", added, "updated", updated, "removed", len(stale))
	if added+updated+len(stale) > 0 && ix.Changed != nil {
		ix.Changed(ctx)
	}
	return nil
}

// Rebuild vacía el índice y lo vuelve a armar desde MongoDB (ADR-006, 4):
// cuando se pierde el volumen de Solr o cambia el esquema.
func (ix *Indexer) Rebuild(ctx context.Context) (int, error) {
	if err := ix.Solr.EnsureSchema(ctx); err != nil {
		return 0, err
	}
	if err := ix.Solr.DeleteAll(ctx); err != nil {
		return 0, err
	}
	total := 0
	var pending []Doc
	err := ix.Source.EachApproved(ctx, func(s model.Summary) error {
		total++
		pending = append(pending, ToDoc(s))
		if len(pending) >= batch {
			err := ix.Solr.Upsert(ctx, pending)
			pending = pending[:0]
			return err
		}
		return nil
	})
	if err != nil {
		return total, err
	}
	if err := ix.Solr.Upsert(ctx, pending); err != nil {
		return total, err
	}
	return total, ix.Solr.Commit(ctx)
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}
