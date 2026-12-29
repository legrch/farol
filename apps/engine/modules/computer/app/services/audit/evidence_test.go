package audit

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestEvidenceIsTheRetainedLog(t *testing.T) {
	s, store, _ := composed(t)
	appended(t, s, entry(t, 1, nil))
	labels := []audit.Label{{WorkspaceID: "w", Label: "Docs"}}
	read, err := Evidence{Log: s}.Retained(t.Context(), writer, labels)
	if err != nil || len(read.Entries) != 1 || !slices.Equal(store.named, labels) {
		t.Fatal(read, store.named, err)
	}
}

// A log that cannot be read is the report's to say.
func TestAnUnavailableLogIsAnError(t *testing.T) {
	read, err := Evidence{}.Retained(t.Context(), writer, nil)
	if !errors.Is(err, errUnavailable) || read.Entries != nil {
		t.Fatal(read, err)
	}
}
