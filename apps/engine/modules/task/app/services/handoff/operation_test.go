package handoff

import (
	"context"
	"testing"

	projectdomain "github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestResultAndOperationComeFromTheJournal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	result := func() (*ResultResult, error) {
		return For(e.Service, allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"})
	}
	if out, err := result(); err != nil || out.Retained || out.Lifecycle != task.Running {
		t.Fatal(out, err)
	}
	e.codex.end("op", task.Completed, "done")
	e.status(id)
	e.codex.down = true // An ended turn needs no provider.
	if out, err := result(); err != nil || !out.Retained || out.Text != "done" {
		t.Fatal(out, err)
	}
	if out, err := For(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "op"}); err != nil || !out.Accepted || out.TaskID != id || out.Action != task.Create || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	// The grant or the caller went while the answer was read.
	e.recheck = task.ErrState
	if out, err := result(); err == nil {
		t.Fatal("disclosed after the grant went", out)
	}
	e.recheck = nil
	asked := 0
	caller := func(context.Context) error {
		if asked++; asked > 1 {
			return task.ErrState
		}
		return nil
	}
	if out, err := For(e.Service, caller).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"}); err == nil {
		t.Fatal("disclosed after the caller went", out)
	}
}

func TestReadOnlyRecoveryAfterRestartChecksTheParticipantAtDisclosure(t *testing.T) {
	ctx := context.Background()
	e := start(t)
	id := e.created("op")
	e.codex.end("op", task.Completed, "retained text")
	e.status(id)
	e.grant.Control = false
	e = e.restart()
	e.codex.down = true
	checks := 0
	e.project = func(_ context.Context, q projectdomain.AgentProject) error {
		checks++
		if q.OwnerID != "owner" || q.Root != e.grant.Selection.Binding().Writer.Path || q.Sandbox != "workspace-write" {
			t.Fatal(q)
		}
		if checks == 2 {
			return task.ErrUnavailable
		}
		return nil
	}
	call := For(e.Service, allowed)
	q := ResultQuery{TaskID: id, DispatchID: "op"}
	if out, err := call.Result(ctx, q); out != nil || err != task.ErrUnavailable || checks != 2 {
		t.Fatal(out, err, checks)
	}
	page, err := call.List(ctx, ListQuery{Limit: 1})
	if err != nil || len(page.Rows) != 1 || page.Rows[0].TaskID != id {
		t.Fatal(page, err)
	}
	if out, err := call.Status(ctx, StatusQuery{TaskID: id, IncludeEvidence: true}); err != nil || out.EvidenceState != EvidenceUnreadable || out.Row.Lifecycle != task.Completed || out.Capabilities != (task.Capabilities{}) {
		t.Fatal(out, err)
	}
	if out, err := call.Result(ctx, q); err != nil || !out.Retained || out.Text != "retained text" {
		t.Fatal(out, err)
	}
	if out, err := call.Operation(ctx, OperationQuery{OperationID: "op"}); err != nil || out.TaskID != id || out.Receipt.Result != "" {
		t.Fatal(out, err)
	}
	if e.codex.sent() != 1 || len(e.clients) != 0 {
		t.Fatal("a read contacted a provider", e.codex.sent(), len(e.clients))
	}
}

func TestReadOnlyProgressNeverOpensAProvider(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.grant.Control = false
	e = e.restart()
	ctx := context.Background()
	call := For(e.Service, allowed)
	out, err := call.Status(ctx, StatusQuery{TaskID: id, IncludeEvidence: true})
	if err != nil || out.Observed || out.Row.Lifecycle != task.Running || out.Capabilities != (task.Capabilities{}) {
		t.Fatal(out, err)
	}
	if out, err := call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"}); err != nil || out.Retained || out.Observed {
		t.Fatal(out, err)
	}
	if e.codex.sent() != 1 || len(e.clients) != 0 {
		t.Fatal(e.codex.sent(), len(e.clients))
	}
}

func TestUnboundProjectDisclosesNothing(t *testing.T) {
	e := start(t)
	e.project = nil
	call := For(e.Service, allowed)
	if out, err := call.List(context.Background(), ListQuery{}); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}
