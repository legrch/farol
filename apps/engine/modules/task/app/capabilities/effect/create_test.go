package effect_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestACallThatIsGoneStoresNothing(t *testing.T) {
	e := start(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stored := e.Bytes()
	if out, err := e.call(handofffixture.Allowed).Create(ctx, creating("op")); err == nil || e.Codex.Sent() != 0 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(out, err)
	}
}

func TestCreateRepeatedAnswersTheStoredReceiptAlsoAfterARestart(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	if !regexp.MustCompile(`^t-[0-9a-f]{24}$`).MatchString(id) {
		t.Fatal(id)
	}
	for range 2 {
		stored := e.Bytes()
		if again := e.Created("op"); again != id || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
			t.Fatal("a repeat did something", again)
		}
		other := creating("op")
		other.Message = "do other work"
		if _, err := e.call(handofffixture.Allowed).Create(context.Background(), other); !errors.Is(err, task.ErrConflict) || e.Codex.Sent() != 1 {
			t.Fatal("other text under the same operation", err)
		}
		e = e.restart()
	}
}

// It is stored, and may run. A repeat that cannot be answered now, because Codex
// was replaced or its approval went, must not read as one that never was.
func TestARepeatOfAStoredChangeIsNeverToldAsRefused(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	e.Codex.End("op", task.Completed, "")
	calls := []func() error{
		func() error {
			_, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
			return err
		},
		func() error {
			_, err := e.call(handofffixture.Allowed).Continue(context.Background(), following(id, "op", "next"))
			return err
		},
		func() error {
			_, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "next", "steer"))
			return err
		},
		func() error {
			_, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "next", "stop"))
			return err
		},
	}
	for n, call := range calls {
		if err := call(); err != nil {
			t.Fatal(n, err)
		}
	}
	another := e.Grant.Selection.(handofffixture.Selection)
	another.Bound.ModelAlias = "another"
	changes := map[string]func(){
		"identity":        func() { e.Recheck = task.ErrIdentity },
		"unavailable":     func() { e.Recheck = task.ErrUnavailable },
		"another binding": func() { e.Grant.Selection = another },
		"no control":      func() { e.Grant.Control = false },
		"no sight":        func() { e.Grant.See = false },
		"expired":         func() { e.Grant.ExpiresAt = e.Now() },
		"withdrawn":       func() { e.Published = task.ErrUnavailable },
	}
	granted := e.Grant
	for n, repeat := range calls {
		for name, change := range changes {
			change()
			if err := repeat(); !errors.Is(err, task.ErrUnknown) {
				t.Error(n, name, err)
			}
			e.Grant, e.Recheck, e.Published = granted, nil, nil
		}
		if err := repeat(); err != nil || e.Codex.Sent() != 4 {
			t.Error(n, err)
		}
	}
	// One that was never stored is refused all the same.
	for name, want := range map[string]error{"another binding": task.ErrNotFound, "no control": task.ErrUnsupported, "expired": task.ErrUnavailable, "withdrawn": task.ErrUnavailable} {
		changes[name]()
		if _, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "next", "new")); !errors.Is(err, want) {
			t.Error(name, err)
		}
		e.Grant, e.Published = granted, nil
	}
	if err := os.WriteFile(filepath.Join(e.Root.Path, "journal.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for n, repeat := range calls {
		if err := repeat(); !errors.Is(err, task.ErrUnknown) {
			t.Error(n, "an unreadable journal", err)
		}
	}
}

func TestCreateOverAnUnreadableJournalIsUnknown(t *testing.T) {
	e := start(t)
	e.Created("op")
	if err := os.WriteFile(filepath.Join(e.Root.Path, "journal.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"op", "new"} {
		if out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating(operation)); !errors.Is(err, task.ErrUnknown) || e.Codex.Sent() != 1 {
			t.Fatal("an unreadable journal was taken for an empty one", out, err)
		}
	}
}

func TestCreateRefusesBeforeAnythingIsStored(t *testing.T) {
	var caller capability.HandoffCaller
	for name, c := range map[string]struct {
		want   error
		change func(*engine, *capability.HandoffCreation)
	}{
		"control":    {task.ErrUnsupported, func(e *engine, _ *capability.HandoffCreation) { e.Grant.Control = false }},
		"see":        {task.ErrUnavailable, func(e *engine, _ *capability.HandoffCreation) { e.Grant.See = false }},
		"expired":    {task.ErrUnavailable, func(e *engine, _ *capability.HandoffCreation) { e.Grant.ExpiresAt = e.Now() }},
		"generation": {task.ErrUnavailable, func(e *engine, _ *capability.HandoffCreation) { e.Grant.Origin.BackendGeneration = "other" }},
		"withdrawn":  {task.ErrUnavailable, func(e *engine, _ *capability.HandoffCreation) { e.Published = task.ErrUnavailable }},
		"capability": {task.ErrUnsupported, func(e *engine, _ *capability.HandoffCreation) { e.Grant.Capabilities.Create = false }},
		"revision":   {task.ErrRevision, func(e *engine, _ *capability.HandoffCreation) { e.Revision = strings.Repeat("f", 40) }},
		"project":    {task.ErrNotFound, func(_ *engine, c *capability.HandoffCreation) { c.ProjectID = "other" }},
		"caller": {task.ErrState, func(_ *engine, c *capability.HandoffCreation) {
			caller = func(context.Context) error { return task.ErrState }
		}},
		"no-caller": {task.ErrUnavailable, func(*engine, *capability.HandoffCreation) { caller = nil }},
		"long":      {task.ErrInvalid, func(_ *engine, c *capability.HandoffCreation) { c.Message = strings.Repeat("a", 8193) }},
		"blank":     {task.ErrInvalid, func(_ *engine, c *capability.HandoffCreation) { c.Message = " \n" }},
		"operation": {task.ErrInvalid, func(_ *engine, c *capability.HandoffCreation) { c.OperationID = "" }},
	} {
		t.Run(name, func(t *testing.T) {
			e := start(t)
			stored, command := e.Bytes(), creating("op")
			caller = handofffixture.Allowed
			c.change(e, &command)
			if out, err := e.call(caller).Create(context.Background(), command); !errors.Is(err, c.want) || e.Codex.Sent() != 0 || !bytes.Equal(stored, e.Bytes()) {
				t.Fatal(out, err)
			}
		})
	}
}

// The caller is withdrawn between the stored intent and the write.
func TestCreateAsksTheCallerAtTheWriteBoundary(t *testing.T) {
	e := start(t)
	command := creating("op")
	caller := func(context.Context) error {
		if op, err := e.Store.Lookup(context.Background(), "op"); err != nil || op != nil {
			return task.ErrUnavailable
		}
		return nil
	}
	if out, err := e.call(caller).Create(context.Background(), command); !errors.Is(err, task.ErrUnknown) || e.Codex.Sent() != 0 {
		t.Fatal("a withdrawn caller reached Codex", out, err)
	}
}

// A lost create keeps the folder, whatever number its volume has now.
func TestALostCreateKeepsARenumberedFolder(t *testing.T) {
	e := start(t)
	e.Codex.Lost = "thread"
	if _, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op")); err != nil {
		t.Fatal(err)
	}
	e.Stop()
	e = e.run(handofffixture.Renumbered(e.Grant))
	if _, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.Codex.Sent() != 1 {
		t.Fatal(err)
	}
}

// The approval is renewed while the create waits. It is started under the new
// one, and told under it.
func TestCreateIsToldUnderTheGrantItWasSentWith(t *testing.T) {
	e := start(t)
	release, err := e.Served.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	lifetime := &waiting{HandoffLifetime: e.Served.HandoffLifetime, waits: make(chan struct{})}
	e.Served.HandoffLifetime = lifetime
	go func() {
		out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
		if err == nil && out.Receipt.State != task.Known {
			err = task.ErrState
		}
		done <- err
	}()
	<-lifetime.waits
	renewed := e.Grant.Selection.(handofffixture.Selection)
	renewed.Approval = "renewed"
	e.Grant.Selection = renewed
	release()
	if err := <-done; err != nil || e.Codex.Sent() != 1 {
		t.Fatal("a known start was not told", err)
	}
}

// waiting says when a change begins to wait for the turnstile.
type waiting struct {
	capability.HandoffLifetime
	waits chan struct{}
}

func (w *waiting) Hold(ctx context.Context) (func(), error) {
	close(w.waits)
	return w.HandoffLifetime.Hold(ctx)
}

func TestCreateRechecksProjectBeforeEachProviderWrite(t *testing.T) {
	for _, afterThread := range []bool{false, true} {
		e := start(t)
		withdrawn := false
		e.Project = func(ctx context.Context, _ publication.AgentProject) (bool, error) {
			op, err := e.Store.Lookup(ctx, "op")
			if op != nil && (!afterThread || op.Lineage.ThreadID != "") {
				withdrawn = true
			}
			return !withdrawn, err
		}
		out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
		if !errors.Is(err, task.ErrUnknown) || out != nil || len(e.Codex.Order) != 0 || (e.Codex.Sent() == 1) != afterThread {
			t.Fatal(afterThread, out, err, e.Codex.Sent(), e.Codex.Order)
		}
	}
}
