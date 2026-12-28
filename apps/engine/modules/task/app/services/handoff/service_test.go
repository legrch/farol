package handoff

import (
	"bytes"
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestNewNeedsEveryPort(t *testing.T) {
	whole := start(t).d
	for name, missing := range map[string]func(*Dependencies){
		"origin":    func(d *Dependencies) { d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", "" },
		"journal":   func(d *Dependencies) { d.Journal = nil },
		"lifetime":  func(d *Dependencies) { d.Lifetime = nil },
		"grants":    func(d *Dependencies) { d.Grants = nil },
		"revisions": func(d *Dependencies) { d.Revisions = nil },
		"ids":       func(d *Dependencies) { d.IDs = nil },
		"clock":     func(d *Dependencies) { d.Clock = nil },
	} {
		d := whole
		missing(&d)
		if s, err := New(d); s != nil || err != task.ErrUnavailable {
			t.Fatal(name, s, err)
		}
	}
}

func TestATaskOfAChatIsNotShown(t *testing.T) {
	e := start(t)
	granted := e.grant
	binding, admission := granted.Selection.Binding(), task.AdmissionBinding{OwnerID: "owner"}
	if !e.visible(&granted, binding, task.Parent{}, admission) {
		t.Fatal("the grant hides its own task")
	}
	if e.visible(&granted, binding, task.Parent{ThreadID: "chat", TurnID: "turn"}, admission) {
		t.Fatal("a Chat task is shown")
	}
	if e.visible(&granted, binding, task.Parent{}, task.AdmissionBinding{}) {
		t.Fatal("a task of no owner is shown")
	}
}

func TestACallThatIsGoneStoresNothing(t *testing.T) {
	e := start(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stored := e.bytes()
	if out, err := For(e.Service, allowed).Create(ctx, creating("op")); err == nil || e.codex.sent() != 0 || !bytes.Equal(stored, e.bytes()) {
		t.Fatal(out, err)
	}
}

// How often the caller is asked is how many places may still keep a change back
// or withhold an answer.
func TestEachOperationAsksItsCallerAsOftenAsBefore(t *testing.T) {
	e := start(t)
	asked := 0
	call := For(e.Service, func(context.Context) error { asked++; return nil })
	ctx, id := context.Background(), e.taskID("op")
	for _, step := range []struct {
		name string
		want int
		ask  func() error
	}{
		{"create", 9, func() error { _, err := call.Create(ctx, creating("op")); return err }},
		{"status", 2, func() error { _, err := call.Status(ctx, StatusQuery{TaskID: id}); return err }},
		{"message", 8, func() error { _, err := call.Message(ctx, following(id, "op", "steer")); return err }},
		{"continue", 8, func() error {
			e.codex.end("op", task.Completed, "")
			_, err := call.Continue(ctx, ContinueCommand(following(id, "op", "next")))
			return err
		}},
		{"stop", 10, func() error { _, err := call.Stop(ctx, stopping(id, "next", "stop")); return err }},
	} {
		asked = 0
		if err := step.ask(); err != nil || asked != step.want {
			t.Fatal(step.name, asked, err)
		}
	}
}

func TestACallWithoutACallerReadsNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.published = task.ErrState // A read of the grant would answer otherwise.
	call, ctx, stored := For(e.Service, nil), context.Background(), e.bytes()
	failed := func(_ any, err error) error { return err }
	for name, err := range map[string]error{
		"catalogue": failed(call.Catalogue(ctx, CatalogueQuery{})),
		"list":      failed(call.List(ctx, ListQuery{})),
		"status":    failed(call.Status(ctx, StatusQuery{TaskID: id})),
		"result":    failed(call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"})),
		"operation": failed(call.Operation(ctx, OperationQuery{OperationID: "op"})),
		"create":    failed(call.Create(ctx, creating("next"))),
		"message":   failed(call.Message(ctx, following(id, "op", "steer"))),
		"continue":  failed(call.Continue(ctx, ContinueCommand(following(id, "op", "next")))),
		"stop":      failed(call.Stop(ctx, stopping(id, "op", "stop"))),
	} {
		if err != task.ErrUnavailable {
			t.Error(name, err)
		}
	}
	if e.codex.sent() != 1 || !bytes.Equal(stored, e.bytes()) {
		t.Fatal("something was stored or sent")
	}
}
