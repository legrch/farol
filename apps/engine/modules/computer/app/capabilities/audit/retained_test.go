package audit

import (
	"context"
	"errors"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// A reader that names the workspaces reads under its names, not the ones told,
// and without the counts it holds itself.
func TestRetainedReadsUnderTheGivenNames(t *testing.T) {
	s, store, _ := composed(t)
	appended(t, s, entry(t, 1, nil))
	store.counters = map[string]audit.Counters{
		writer:  {WriteFailures: 5},
		"other": {WriteFailures: 2},
	}
	store.corrupt, store.incomplete = 1, true
	s.own.DroppedEntries = 4
	pruned := store.pruned
	labels := []audit.Label{{WorkspaceID: "w", Label: "Docs"}}
	read, err := s.Retained(context.Background(), capabilityport.RetainedParams{
		Writer: writer,
		Labels: labels,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(store.named, labels) || len(read.Entries) != 1 || read.Counters.WriteFailures != 2 ||
		read.Counters.DroppedEntries != 4 || read.Corrupt != 1 || !read.Incomplete || store.pruned != pruned || len(s.held) != 0 {
		t.Fatal(store.named, read)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := s.Retained(ended, capabilityport.RetainedParams{
		Writer: "",
		Labels: nil,
	}); got.Entries != nil || err == nil {
		t.Fatal(got, err)
	}
}

func TestEvidenceIsTheRetainedLog(t *testing.T) {
	s, store, _ := composed(t)
	appended(t, s, entry(t, 1, nil))
	labels := []audit.Label{{WorkspaceID: "w", Label: "Docs"}}
	read, err := s.Retained(t.Context(), capabilityport.RetainedParams{
		Writer: writer,
		Labels: labels,
	})
	if err != nil || len(read.Entries) != 1 || !slices.Equal(store.named, labels) {
		t.Fatal(read, store.named, err)
	}
}

// A log that cannot be read is the report's to say.
func TestAnUnavailableLogIsAnError(t *testing.T) {
	var absent *Capability
	read, err := absent.Retained(t.Context(), capabilityport.RetainedParams{
		Writer: writer,
		Labels: nil,
	})
	if !errors.Is(err, errUnavailable) || read.Entries != nil {
		t.Fatal(read, err)
	}
}
