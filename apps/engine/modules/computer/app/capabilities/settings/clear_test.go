package settings

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestClearWithoutPendingEdit(t *testing.T) {
	s, w := open(t, verified(t))
	ctx := context.Background()
	cleared := s.clearEdit(ctx, "x")
	outcome(t, cleared, Refused, "WORKSPACE_MUTATION_NOT_PENDING")
	if w.order() != "" {
		t.Fatal("nothing to do")
	}
}

// Clearing a route moves the revision even when the profile has none.
func TestClearAdvancesTheRevisionWithOrWithoutASavedRoute(t *testing.T) {
	s, w := open(t, verified(t))
	before := w.file
	over := before.Count("revision")
	clear := func() {
		t.Helper()
		apply, err := (commanding{s}).Applied(authority.Change{
			Kind:  "clearCodexRoute",
			Input: []byte("{}"),
		})
		if err != nil {
			t.Fatal(err)
		}
		got, err := apply(t.Context())
		if err != nil || got.Status != connector.RecordDone || got.Code != "" {
			t.Fatal(got, err)
		}
	}
	clear()
	if w.file.Count("revision") != over+1 || !document.Same(w.file.With("revision", over), before) {
		t.Fatal("without a route: ", string(document.Compact(w.file)))
	}
	s, w = open(t, verified(t).With("nativeHosts.taskRoute", route(t, "1")))
	if got := s.Current(t.Context()).At("nativeHosts.taskRoute"); !document.Same(got, route(t, "1")) {
		t.Fatal("the saved route was lost on load")
	}
	over = w.file.Count("revision")
	clear()
	if w.file.Count("revision") != over+1 || w.file.At("nativeHosts.taskRoute") != nil {
		t.Fatal("with a route: ", string(document.Compact(w.file)))
	}
}
