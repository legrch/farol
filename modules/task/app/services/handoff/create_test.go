package handoff

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/task/app/ports/capability"
	"github.com/legrch/farol/modules/task/domain/task"
)

func TestCreateRepeatedConcurrentlyStartsOneWorker(t *testing.T) {
	e := start(t)
	var wait sync.WaitGroup
	for range 16 {
		wait.Go(func() {
			out, err := e.Create(context.Background(), creating("op"))
			if err == nil && out.Receipt.State != task.Known || err != nil && !errors.Is(err, capability.ErrHandoffHeld) {
				t.Error("neither the receipt nor in progress", out, err)
			}
		})
	}
	wait.Wait()
	if e.codex.sent() != 1 || len(e.rows()) != 1 {
		t.Fatal("dispatches", e.codex.sent())
	}
}

func TestCreateRepeatedAnswersTheStoredReceiptAlsoAfterARestart(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if !regexp.MustCompile(`^t-[0-9a-f]{24}$`).MatchString(id) {
		t.Fatal(id)
	}
	for range 2 {
		stored := e.bytes()
		if again := e.created("op"); again != id || e.codex.sent() != 1 || !bytes.Equal(stored, e.bytes()) {
			t.Fatal("a repeat did something", again)
		}
		other := creating("op")
		other.Message = "do other work"
		if _, err := e.Create(context.Background(), other); !errors.Is(err, task.ErrConflict) || e.codex.sent() != 1 {
			t.Fatal("other text under the same operation", err)
		}
		e = e.restart()
	}
}

func TestCreateWithALostAnswerStaysUnknownAndIsNeverSentAgain(t *testing.T) {
	e := start(t)
	e.codex.lost = true
	for range 3 {
		out, err := e.Create(context.Background(), creating("op"))
		if err != nil || !out.Accepted || out.Receipt.State != task.Uncertain || out.DispatchID != "" || e.codex.sent() != 1 {
			t.Fatal(out, err, e.codex.sent())
		}
		if s := e.status(out.TaskID); s.Row.Pending != task.Create || s.Row.Lifecycle != task.Unknown || s.Capabilities != (task.Capabilities{}) {
			t.Fatal("an unknown outcome was settled", s)
		}
		if _, err := e.Create(context.Background(), creating("second")); !errors.Is(err, ErrBusy) || e.codex.sent() != 1 {
			t.Fatal("a second worker beside an unknown one", err)
		}
		e = e.restart()
	}
}

func TestCreateOverAnUnreadableJournalIsUnknown(t *testing.T) {
	e := start(t)
	e.created("op")
	if err := os.WriteFile(filepath.Join(e.root.Path, "journal.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"op", "new"} {
		if out, err := e.Create(context.Background(), creating(operation)); !errors.Is(err, task.ErrUnknown) || e.codex.sent() != 1 {
			t.Fatal("an unreadable journal was taken for an empty one", out, err)
		}
	}
}

func TestCreateRefusesBeforeAnythingIsStored(t *testing.T) {
	for name, c := range map[string]struct {
		want   error
		change func(*engine, *CreateCommand)
	}{
		"control":    {task.ErrUnsupported, func(e *engine, _ *CreateCommand) { e.grant.Control = false }},
		"see":        {task.ErrUnavailable, func(e *engine, _ *CreateCommand) { e.grant.See = false }},
		"expired":    {task.ErrUnavailable, func(e *engine, _ *CreateCommand) { e.grant.ExpiresAt = e.Now() }},
		"generation": {task.ErrUnavailable, func(e *engine, _ *CreateCommand) { e.grant.Origin.BackendGeneration = "other" }},
		"withdrawn":  {task.ErrUnavailable, func(e *engine, _ *CreateCommand) { e.published = task.ErrUnavailable }},
		"capability": {task.ErrUnsupported, func(e *engine, _ *CreateCommand) { e.grant.Capabilities.Create = false }},
		"revision":   {ErrRevision, func(e *engine, _ *CreateCommand) { e.head = strings.Repeat("f", 40) }},
		"project":    {task.ErrNotFound, func(_ *engine, c *CreateCommand) { c.ProjectID = "other" }},
		"caller":     {task.ErrState, func(_ *engine, c *CreateCommand) { c.Caller = func(context.Context) error { return task.ErrState } }},
		"no-caller":  {task.ErrUnavailable, func(_ *engine, c *CreateCommand) { c.Caller = nil }},
		"long":       {task.ErrInvalid, func(_ *engine, c *CreateCommand) { c.Message = strings.Repeat("a", 8193) }},
		"blank":      {task.ErrInvalid, func(_ *engine, c *CreateCommand) { c.Message = " \n" }},
		"operation":  {task.ErrInvalid, func(_ *engine, c *CreateCommand) { c.OperationID = "" }},
	} {
		t.Run(name, func(t *testing.T) {
			e := start(t)
			stored, command := e.bytes(), creating("op")
			c.change(e, &command)
			if out, err := e.Create(context.Background(), command); !errors.Is(err, c.want) || e.codex.sent() != 0 || !bytes.Equal(stored, e.bytes()) {
				t.Fatal(out, err)
			}
		})
	}
}

// The caller is withdrawn between the stored intent and the write.
func TestCreateAsksTheCallerAtTheWriteBoundary(t *testing.T) {
	e := start(t)
	command := creating("op")
	command.Caller = func(context.Context) error {
		if op, err := e.store.Lookup(context.Background(), "op"); err != nil || op != nil {
			return task.ErrUnavailable
		}
		return nil
	}
	if out, err := e.Create(context.Background(), command); !errors.Is(err, task.ErrUnknown) || e.codex.sent() != 0 {
		t.Fatal("a withdrawn caller reached Codex", out, err)
	}
}

func TestCreateSeesThatTheTaskBeforeHasEnded(t *testing.T) {
	e := start(t)
	e.created("first")
	if _, err := e.Create(context.Background(), creating("second")); !errors.Is(err, ErrBusy) || e.codex.sent() != 1 {
		t.Fatal("a second active task", err)
	}
	e.codex.end("first", task.Completed, "done")
	e.created("second")
}

// The folder is one, whatever the policy a worker was started under.
func TestCreateRefusesASecondWorkerInTheFolderUnderAnotherPolicy(t *testing.T) {
	e := start(t)
	e.created("first")
	chosen := e.grant.Selection.(selection)
	chosen.binding.ConfigDigest = strings.Repeat("b", 64)
	e.grant.Selection = chosen
	if _, err := e.Create(context.Background(), creating("second")); !errors.Is(err, ErrBusy) || e.codex.sent() != 1 || len(e.rows()) != 0 {
		t.Fatal(err)
	}
}
