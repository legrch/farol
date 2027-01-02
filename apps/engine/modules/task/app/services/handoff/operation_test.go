package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestResultAndOperationComeFromTheJournal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	result := func() (*ReadHandoffResultResult, error) {
		return e.call(handofffixture.Allowed).ReadHandoffResult(context.Background(), ReadHandoffResultCommand{
			TaskID:     id,
			DispatchID: "op",
		})
	}
	if out, err := result(); err != nil || out.Retained || out.Lifecycle != task.Running {
		t.Fatal(out, err)
	}
	e.Codex.End("op", task.Completed, "done")
	e.status(id)
	e.Codex.Down = true // An ended turn needs no provider.
	if out, err := result(); err != nil || !out.Retained || out.Text != "done" {
		t.Fatal(out, err)
	}
	if out, err := e.call(handofffixture.Allowed).ReadOperation(context.Background(), ReadOperationQuery{OperationID: "op"}); err != nil || !out.Accepted || out.TaskID != id || out.Action != task.Create || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	// The grant or the caller went while the answer was read.
	e.Recheck = domain.ErrState
	if out, err := result(); err == nil {
		t.Fatal("disclosed after the grant went", out)
	}
	e.Recheck = nil
	asked := 0
	caller := func(context.Context) error {
		if asked++; asked > 1 {
			return domain.ErrState
		}
		return nil
	}
	if out, err := e.call(caller).ReadHandoffResult(context.Background(), ReadHandoffResultCommand{
		TaskID:     id,
		DispatchID: "op",
	}); err == nil {
		t.Fatal("disclosed after the caller went", out)
	}
}

func TestReadOnlyRecoveryAfterRestartChecksTheParticipantAtDisclosure(t *testing.T) {
	ctx := context.Background()
	e := start(t)
	id := e.created("op")
	e.Codex.End("op", task.Completed, "retained text")
	e.status(id)
	e = e.restart()
	e.Codex.Down = true
	checks := 0
	e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
		checks++
		if q.OwnerID != "owner" || q.Root != e.Grant.Selection.Binding().Writer.Path || q.Sandbox != "workspace-write" {
			t.Fatal(q)
		}
		if checks == 2 {
			return false, domain.ErrUnavailable
		}
		return false, nil
	}
	call := e.call(handofffixture.Allowed)
	q := ReadHandoffResultCommand{
		TaskID:     id,
		DispatchID: "op",
	}
	if out, err := call.ReadHandoffResult(ctx, q); out != nil || err != domain.ErrUnavailable || checks != 2 {
		t.Fatal(out, err, checks)
	}
	page, err := call.ListHandoffs(ctx, ListHandoffsQuery{Limit: 1})
	if err != nil || len(page.Rows) != 1 || page.Rows[0].TaskID != id {
		t.Fatal(page, err)
	}
	if out, err := call.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{
		TaskID:          id,
		IncludeEvidence: true,
	}); err != nil || out.EvidenceState != evidenceUnreadable || out.Row.Lifecycle != task.Completed || out.Capabilities != (task.Capabilities{}) {
		t.Fatal(out, err)
	}
	if out, err := call.ReadHandoffResult(ctx, q); err != nil || !out.Retained || out.Text != "retained text" {
		t.Fatal(out, err)
	}
	if out, err := call.ReadOperation(ctx, ReadOperationQuery{OperationID: "op"}); err != nil || out.TaskID != id || out.Receipt.Result != "" {
		t.Fatal(out, err)
	}
	if e.Codex.Sent() != 1 || len(e.Clients) != 0 {
		t.Fatal("a read contacted a provider", e.Codex.Sent(), len(e.Clients))
	}
}

func TestReadOnlyProgressNeverOpensAProvider(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Grant.Control = false
	e = e.restart()
	ctx := context.Background()
	call := e.call(handofffixture.Allowed)
	out, err := call.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{
		TaskID:          id,
		IncludeEvidence: true,
	})
	if err != nil || out.Observed || out.Row.Lifecycle != task.Running || out.Capabilities != (task.Capabilities{}) {
		t.Fatal(out, err)
	}
	if out, err := call.ReadHandoffResult(ctx, ReadHandoffResultCommand{
		TaskID:     id,
		DispatchID: "op",
	}); err != nil || out.Retained || out.Observed {
		t.Fatal(out, err)
	}
	if e.Codex.Sent() != 1 || len(e.Clients) != 0 {
		t.Fatal(e.Codex.Sent(), len(e.Clients))
	}
}

func TestCollectDistinguishesNeverKnownFromAnUnreadableAnswer(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.Lost = "start"
	ctx := context.Background()
	if _, err := e.call(handofffixture.Allowed).SendMessage(ctx, following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.Codex.End("op", task.Completed, "")
	if unfinished(t, e) {
		t.Fatal("kept polling a completed turn")
	}
	e = e.restart()
	call := e.call(handofffixture.Allowed)
	op, err := call.ReadOperation(ctx, ReadOperationQuery{OperationID: "steer"})
	if err != nil || op.Receipt != neverKnown {
		t.Fatal(op, err)
	}
	out, err := call.ReadHandoffResult(ctx, ReadHandoffResultCommand{
		TaskID:     id,
		DispatchID: "op",
	})
	if err != nil || out.Retained || !out.Observed || out.Lifecycle != task.Completed || e.Codex.Sent() != 2 || len(e.Clients) != 0 {
		t.Fatal(out, err, e.Codex.Sent())
	}
}
