package model

import (
	"crypto/rand"
	"fmt"
)

// EventRated avisa que cambió la calificación de un resumen aprobado. Lo
// consume sólo el indexador de búsqueda (cola forum.search-indexer), para
// que el filtro y el orden por calificación de Solr no esperen a la
// reconciliación (ADR-006, actualización del 2026-12-07). No lleva quién
// calificó: el indexador relee el resumen en MongoDB.
//
// A diferencia de los eventos de moderación, que quedan en el outbox como
// historia del resumen, un summary.rated se saca del outbox apenas se publica:
// hay uno por calificación y, si se guardaran, el documento crecería sin límite.
const EventRated = "summary.rated"

// NewEventID genera un eventId: un UUID v4 (ADR-005, 3.2), que es la clave
// con la que los consumidores descartan duplicados.
func NewEventID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40 // versión 4
	b[8] = (b[8] & 0x3f) | 0x80 // variante RFC 4122
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
