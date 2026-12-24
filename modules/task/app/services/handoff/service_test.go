package handoff

import (
	"bytes"
	"context"
	"testing"

	"github.com/legrch/farol/modules/task/domain/task"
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

func TestAReadDuringAChangeAnswersFromTheJournal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.end("op", task.Completed, "done")
	release, err := e.d.Lifetime.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	stored := e.bytes()
	if s := e.status(id); s.Row.Lifecycle != task.Running || !bytes.Equal(stored, e.bytes()) {
		t.Fatal("observed beside a change", s)
	}
	release()
	if s := e.status(id); s.Row.Lifecycle != task.Completed {
		t.Fatal(s)
	}
}

func TestACallThatIsGoneStoresNothing(t *testing.T) {
	e := start(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stored := e.bytes()
	if out, err := e.Create(ctx, creating("op")); err == nil || e.codex.sent() != 0 || !bytes.Equal(stored, e.bytes()) {
		t.Fatal(out, err)
	}
}
