package settings

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

// unsettled is a saved document whose connector start came to no known end.
func unsettled(t *testing.T) *document.Object {
	t.Helper()
	sha := strings.Repeat("c", 64)
	runtime, err := document.Decode([]byte(`{"state":"outcome_unknown","runtimeGeneration":"` + sha + `","computerGeneration":1,"buildId":"` + sha +
		`","connectorGeneration":1,"observedAt":"2026-12-23T00:00:00.000Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	d := verified(t)
	d, err = document.Parse(d.With("connectors.secureMcp.generation", uint64(1)).With("connectors.secureMcp.runtime", runtime).
		With("setup.connect.outcomeUnknown", true))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func settle(t *testing.T, s *Capability) Outcome {
	t.Helper()
	result := s.settleTurn(context.Background())
	return result
}

func TestSettleWritesTheStopOfAnUnknownRuntimeOnce(t *testing.T) {
	s, w := open(t, unsettled(t))
	got := settle(t, s)
	outcome(t, got, Done, "")
	if settings.Uncertain(got.Document) || got.Document.Get("connectors.secureMcp.runtime") != nil ||
		got.Document.Count("revision") != 2 || !document.Same(got.Document, w.file) {
		t.Fatal(got.Document.Count("revision"), w.order())
	}
	w.asked = nil
	outcome(t, settle(t, s), Done, "")
	if w.order() != "" {
		t.Fatal("written again")
	}
}

func TestSettleThatWritesNothingLeavesTheUnknown(t *testing.T) {
	saved := unsettled(t)
	s, w := open(t, saved)
	w.save = errPort
	got := settle(t, s)
	outcome(t, got, Refused, "SETTINGS_WRITE_FAILED")
	if !settings.Unsettled(got.Document) || w.file != saved {
		t.Fatal("moved")
	}
}

// Only a fresh start says anything about the run before it.
func TestOnlyAFreshStartSettlesAtTheLoad(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		w := &world{
			t:    t,
			file: unsettled(t),
		}
		s := New(settingsfixture.Complete(Deps{
			Documents: w,
			History:   w,
			IDs:       freshIDs(func() string { return computerID }),
		}))
		result := s.Initialize(context.Background(), fresh)
		outcome(t, result, Done, "")
		if settings.Unsettled(result.Document) == fresh || settings.Unsettled(w.file) == fresh {
			t.Fatal("fresh", fresh)
		}
	}
}

func TestSettleWithoutADocumentIsRefused(t *testing.T) {
	w := &world{
		t:     t,
		loads: 1,
	}
	s, _ := initialize(t, w)
	outcome(t, settle(t, s), Refused, "SETTINGS_UNAVAILABLE")
}
