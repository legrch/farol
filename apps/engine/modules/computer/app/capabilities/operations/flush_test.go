package operations

import (
	"testing"
)

func TestAFlushStoresAWritersCounts(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	if saved, err := l.Flush(t.Context(), writer, []byte(`{"writeFailures":2}`)); err != nil || !saved || store.counters[writer].WriteFailures != 2 {
		t.Fatal(saved, err, store.counters)
	}
}
