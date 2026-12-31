package operations

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// The log's answer to a batch is the caller's.
func TestAnAppendAnswersEachItem(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	entries, saved, err := l.Append(t.Context(), writer, []audit.Item{{Event: event()}, {Event: []byte(`{}`)}}, []byte(`{"writeFailures":0}`))
	if err != nil || !saved || !slices.Equal(entries, []string{audit.AppendKept, audit.AppendRefused}) || len(store.entries) != 1 {
		t.Fatal(entries, saved, err, store.entries)
	}
}
