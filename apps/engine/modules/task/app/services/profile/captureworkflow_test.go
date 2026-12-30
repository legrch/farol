package profile

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

func TestCaptureWorkflowRefusesBeforeItHoldsAnything(t *testing.T) {
	ctx := context.Background()
	first := workflowScope("first", "turn")
	f := newWorkflowFixture(t)
	f.choose(t, first, "chat")
	f.choose(t, workflowScope("elsewhere", "turn"), "other")
	many := make([]task.CurrentBinding, wf.MaxSteps+1)
	for name, change := range map[string]func(*CaptureCommand){
		"no-scope":    func(c *CaptureCommand) { c.Scope = nil },
		"many-scopes": func(c *CaptureCommand) { c.Scope = many },
		"capacity":    func(c *CaptureCommand) { c.Capacity = 0 },
		"over":        func(c *CaptureCommand) { c.Capacity = 1025 },
		"thread":      func(c *CaptureCommand) { c.Parent.ThreadID = "" },
		"turn":        func(c *CaptureCommand) { c.Parent.TurnID = "" },
	} {
		command := f.captureCommand(first)
		change(&command)
		f.calls = nil
		if w, err := CaptureWorkflow(ctx, f.service, f.dependencies(), command); w != nil || err != wf.ErrWorkflowInvalid || f.calls != nil {
			t.Fatal(name, w, err, f.calls)
		}
	}
	deps := f.dependencies()
	deps.Composer = nil
	if w, err := CaptureWorkflow(ctx, f.service, deps, f.captureCommand(first)); w != nil || err != wf.ErrWorkflowInvalid || f.calls != nil {
		t.Fatal("composer", w, err, f.calls)
	}
	for name, change := range map[string]func(*CaptureCommand){
		"unknown-task": func(c *CaptureCommand) { c.Scope = []task.CurrentBinding{workflowScope("absent", "turn")} },
		"unknown-turn": func(c *CaptureCommand) { c.Scope = []task.CurrentBinding{workflowScope("first", "later")} },
		"duplicate":    func(c *CaptureCommand) { c.Scope = []task.CurrentBinding{first, first} },
		"other-parent": func(c *CaptureCommand) { c.Parent.ThreadID = "another" },
		"other-chat": func(c *CaptureCommand) {
			c.Scope = []task.CurrentBinding{workflowScope("elsewhere", "turn")}
		},
		"unknown-handle": func(c *CaptureCommand) { c.ChatHandle = "absent" },
	} {
		command := f.captureCommand(first)
		change(&command)
		if w, err := CaptureWorkflow(ctx, f.service, f.dependencies(), command); w != nil || err != wf.ErrWorkflowIdentity {
			t.Fatal(name, w, err)
		}
	}
	conversation := f.chat.Conversation
	f.chat.Conversation = nil
	if _, err := CaptureWorkflow(ctx, f.service, f.dependencies(), f.captureCommand(first)); err != wf.ErrWorkflowIdentity {
		t.Fatal("captured a turn without a conversation", err)
	}
	f.chat.Conversation = conversation
	f.stored = nil
	if _, err := CaptureWorkflow(ctx, f.service, f.dependencies(), f.captureCommand(first)); err != wf.ErrWorkflowUnavailable {
		t.Fatal("captured without a participating store", err)
	}
	f.stored = f.store
	broken := errors.New("runner refused")
	f.runnerErr = broken
	if w, err := CaptureWorkflow(ctx, f.service, f.dependencies(), f.captureCommand(first)); w != nil || err != broken {
		t.Fatal(w, err)
	}
	f.runnerErr, f.bound = nil, false
	if _, err := CaptureWorkflow(ctx, f.service, f.dependencies(), f.captureCommand(first)); err != wf.ErrWorkflowInvalid {
		t.Fatal("unbound lifetime captured", err)
	}
	f.bound = true
	f.closed.Store(true)
	if _, err := CaptureWorkflow(ctx, f.service, f.dependencies(), f.captureCommand(first)); err != task.ErrUnavailable {
		t.Fatal("closed lifetime captured", err)
	}
	if _, err := CaptureWorkflow(ctx, nil, f.dependencies(), f.captureCommand(first)); err != task.ErrUnavailable {
		t.Fatal("absent lifetime captured", err)
	}
}

func TestCaptureWorkflowKeepsTheStoreItWasCapturedOver(t *testing.T) {
	f := newWorkflowFixture(t)
	w, _, _ := f.captured(t)
	if w.Joined() != repo.WorkflowStore(f.store) {
		t.Fatal("captured another store", w.Joined())
	}
	// An equal twin is not the captured object.
	twin := *f.store
	for _, replacement := range []repo.WorkflowStore{&twin, nil} {
		f.stored = replacement
		if _, err := w.Selected(context.Background(), "first"); err != wf.ErrWorkflowIdentity {
			t.Fatal("replaced store kept the workflow", err)
		}
	}
	var absent *Workflow
	if _, err := absent.Selected(context.Background(), "first"); err != wf.ErrWorkflowUnavailable {
		t.Fatal(err)
	}
}
