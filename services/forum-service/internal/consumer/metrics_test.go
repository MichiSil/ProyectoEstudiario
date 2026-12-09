package consumer

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

// Los cuatro resultados existen desde el arranque, en 0. Si la serie dlq
// apareciera directamente en 1, increase() no lo vería e IndexadorEnLaDLQ no
// saltaría. Este archivo va antes que search_index_test.go, así el test corre
// antes de que los demás sumen.
func TestEventosDelIndexadorArrancanEnCero(t *testing.T) {
	const want = `
# HELP forum_search_index_events_total Eventos de forum.search-indexer procesados, por resultado: indexed, removed, retry o dlq.
# TYPE forum_search_index_events_total counter
forum_search_index_events_total{result="dlq"} 0
forum_search_index_events_total{result="indexed"} 0
forum_search_index_events_total{result="removed"} 0
forum_search_index_events_total{result="retry"} 0
`
	if err := testutil.CollectAndCompare(indexEvents, strings.NewReader(want)); err != nil {
		t.Error(err)
	}
}
