package handoff

import (
	"context"
	"slices"
	"testing"

	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestOnlyAnUnsettledRowOrAnOfferAsksForACodex(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	ctx := context.Background()
	call := forCaller(e.Service, allowed)
	// Running: once, with a start allowed, before the turnstile.
	if s := e.status(id); !s.Observed || !slices.Equal(w.begins, []bool{true}) || !slices.Equal(w.free, []bool{true}) {
		t.Fatal(s, w.begins, w.free)
	}
	e.codex.end("op", task.Completed, "done")
	e.status(id)
	asked := w.looks()
	// Ended: a result asks nothing, and so does a status that offers nothing.
	if out, err := call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"}); err != nil || out.Text != "done" || !out.Observed || w.looks() != asked {
		t.Fatal(out, err, w.looks())
	}
	e.rights.Control = false
	s, err := forCaller(e.Service, allowed).Status(ctx, StatusQuery{TaskID: id})
	if err != nil || !s.Observed || w.looks() != asked {
		t.Fatal(s, err, w.looks())
	}
	if _, err := forCaller(e.Service, allowed).Status(ctx, StatusQuery{TaskID: id, IncludeEvidence: true}); err != nil || w.looks() != asked+1 {
		t.Fatal(err, w.looks())
	}
	e.rights.Control = true
	if s, err := forCaller(e.Service, allowed).Status(ctx, StatusQuery{TaskID: id}); err != nil || !s.Capabilities.Continue || w.looks() != asked+2 {
		t.Fatal(s, err, w.looks())
	}
}

func TestWithoutACodexTheStoredRowAnswers(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	w.missing = func(task.Binding) error { return &codexdomain.Failure{Code: codexdomain.DaemonUnavailable} }
	before := len(e.clients)
	s := e.status(id)
	if s.Observed || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) || s.MayNeedApproval || len(e.clients) != before {
		t.Fatal(s)
	}
	if out, err := forCaller(e.Service, allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"}); err != nil || out.Observed || out.Lifecycle != task.Running {
		t.Fatal(out, err)
	}
}

// The agent grant proves every action, and only the run's right to control
// offers one.
func TestAStatusWithoutTheRightToControlOffersNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.agents()
	if s := e.status(id); !s.Capabilities.Message || !s.Capabilities.Cancel || s.MayNeedApproval {
		t.Fatal(s)
	}
	e.rights.Control = false
	if s := e.status(id); !s.Observed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
}

func TestTheSavedRouteIsAskedFirst(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	e.published = nil
	if s := e.status(id); !s.Observed || !s.MayNeedApproval || w.looks() != 0 {
		t.Fatal(s, w.looks())
	}
}
