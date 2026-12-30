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

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCreateRepeatedConcurrentlyStartsOneWorker(t *testing.T) {
	e := start(t)
	var wait sync.WaitGroup
	for range 16 {
		wait.Go(func() {
			out, err := For(e.Service, allowed).Create(context.Background(), creating("op"))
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
		if _, err := For(e.Service, allowed).Create(context.Background(), other); !errors.Is(err, task.ErrConflict) || e.codex.sent() != 1 {
			t.Fatal("other text under the same operation", err)
		}
		e = e.restart()
	}
}

func TestCreateWithALostAnswerStaysUnknownAndIsNeverSentAgain(t *testing.T) {
	e := start(t)
	e.codex.lost = "thread"
	for range 3 {
		out, err := For(e.Service, allowed).Create(context.Background(), creating("op"))
		if err != nil || !out.Accepted || out.Receipt.State != task.Uncertain || out.DispatchID != "" || e.codex.sent() != 1 {
			t.Fatal(out, err, e.codex.sent())
		}
		if s := e.status(out.TaskID); s.Row.Pending != task.Create || s.Row.Lifecycle != task.Unknown || s.Capabilities != (task.Capabilities{}) {
			t.Fatal("an unknown outcome was settled", s)
		}
		if _, err := For(e.Service, allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.codex.sent() != 1 {
			t.Fatal("a second worker beside an unknown one", err)
		}
		e = e.restart()
	}
}

// It is stored, and may run. A repeat that cannot be answered now, because Codex
// was replaced or its approval went, must not read as one that never was.
func TestARepeatOfAStoredChangeIsNeverToldAsRefused(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.end("op", task.Completed, "")
	calls := []func() error{
		func() error {
			_, err := For(e.Service, allowed).Create(context.Background(), creating("op"))
			return err
		},
		func() error {
			_, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next")))
			return err
		},
		func() error {
			_, err := For(e.Service, allowed).Message(context.Background(), following(id, "next", "steer"))
			return err
		},
		func() error {
			_, err := For(e.Service, allowed).Stop(context.Background(), stopping(id, "next", "stop"))
			return err
		},
	}
	for n, call := range calls {
		if err := call(); err != nil {
			t.Fatal(n, err)
		}
	}
	another := e.grant.Selection.(selection)
	another.binding.ModelAlias = "another"
	changes := map[string]func(){
		"identity":        func() { e.recheck = task.ErrIdentity },
		"unavailable":     func() { e.recheck = task.ErrUnavailable },
		"another binding": func() { e.grant.Selection = another },
		"no control":      func() { e.grant.Control = false },
		"no sight":        func() { e.grant.See = false },
		"expired":         func() { e.grant.ExpiresAt = e.Now() },
		"withdrawn":       func() { e.published = task.ErrUnavailable },
	}
	granted := e.grant
	for n, repeat := range calls {
		for name, change := range changes {
			change()
			if err := repeat(); !errors.Is(err, task.ErrUnknown) {
				t.Error(n, name, err)
			}
			e.grant, e.recheck, e.published = granted, nil, nil
		}
		if err := repeat(); err != nil || e.codex.sent() != 4 {
			t.Error(n, err)
		}
	}
	// One that was never stored is refused all the same.
	for name, want := range map[string]error{"another binding": task.ErrNotFound, "no control": task.ErrUnsupported, "expired": task.ErrUnavailable, "withdrawn": task.ErrUnavailable} {
		changes[name]()
		if _, err := For(e.Service, allowed).Message(context.Background(), following(id, "next", "new")); !errors.Is(err, want) {
			t.Error(name, err)
		}
		e.grant, e.published = granted, nil
	}
	if err := os.WriteFile(filepath.Join(e.root.Path, "journal.json"), []byte("{"), 0600); err != nil {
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
	e.created("op")
	if err := os.WriteFile(filepath.Join(e.root.Path, "journal.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"op", "new"} {
		if out, err := For(e.Service, allowed).Create(context.Background(), creating(operation)); !errors.Is(err, task.ErrUnknown) || e.codex.sent() != 1 {
			t.Fatal("an unreadable journal was taken for an empty one", out, err)
		}
	}
}

func TestCreateRefusesBeforeAnythingIsStored(t *testing.T) {
	var caller capability.HandoffCaller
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
		"caller":     {task.ErrState, func(_ *engine, c *CreateCommand) { caller = func(context.Context) error { return task.ErrState } }},
		"no-caller":  {task.ErrUnavailable, func(*engine, *CreateCommand) { caller = nil }},
		"long":       {task.ErrInvalid, func(_ *engine, c *CreateCommand) { c.Message = strings.Repeat("a", 8193) }},
		"blank":      {task.ErrInvalid, func(_ *engine, c *CreateCommand) { c.Message = " \n" }},
		"operation":  {task.ErrInvalid, func(_ *engine, c *CreateCommand) { c.OperationID = "" }},
	} {
		t.Run(name, func(t *testing.T) {
			e := start(t)
			stored, command := e.bytes(), creating("op")
			caller = allowed
			c.change(e, &command)
			if out, err := For(e.Service, caller).Create(context.Background(), command); !errors.Is(err, c.want) || e.codex.sent() != 0 || !bytes.Equal(stored, e.bytes()) {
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
		if op, err := e.store.Lookup(context.Background(), "op"); err != nil || op != nil {
			return task.ErrUnavailable
		}
		return nil
	}
	if out, err := For(e.Service, caller).Create(context.Background(), command); !errors.Is(err, task.ErrUnknown) || e.codex.sent() != 0 {
		t.Fatal("a withdrawn caller reached Codex", out, err)
	}
}

// The caller fails one of the questions after the intent was stored. Nothing of
// the turn was sent then, which Farol knows: the start is refused, never pending,
// and neither the folder nor the task is lost.
func TestAStartThatFarolKeptBackIsRefused(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		codes, empty := map[string]int{}, 0
		for at, asking := 0, true; asking; at++ {
			e := start(t)
			id := e.taskID("op")
			if action == task.Continue {
				id = e.created("before")
				e.codex.end("before", task.Completed, "")
			}
			turns, asked := len(e.codex.order), 0
			asking = false
			caller := func(context.Context) error {
				if op, err := e.store.Lookup(context.Background(), "op"); err != nil || op == nil || op.Settled {
					return err
				}
				if asked++; asked > at && !asking {
					asking = true
					return task.ErrUnavailable
				}
				return nil
			}
			var receipt task.Receipt
			var err error
			if action == task.Create {
				command := creating("op")
				var out *CreateResult
				if out, err = For(e.Service, caller).Create(context.Background(), command); err == nil {
					receipt = out.Receipt
				}
			} else {
				command := ContinueCommand(following(id, "before", "op"))
				var out *ContinueResult
				if out, err = For(e.Service, caller).Continue(context.Background(), command); err == nil {
					receipt = out.Receipt
				}
			}
			if err != nil || receipt.State == task.Uncertain || (receipt.State == task.Known) != (len(e.codex.order) > turns) || e.status(id).Row.Pending != "" {
				t.Fatal(action, at, receipt, err)
			}
			if receipt.State == task.Known {
				continue
			}
			codes[receipt.Code]++
			if action == task.Continue {
				if out, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "before", "next"))); err != nil || out.Receipt.State != task.Known {
					t.Fatal(at, "the task takes no turn", out, err)
				}
				continue
			}
			if e.codex.sent() == 1 {
				empty++
			}
			e.created("next")
			e.codex.end("next", task.Completed, "")
			e = e.restart()
			if again, err := For(e.Service, allowed).Create(context.Background(), creating("op")); err != nil || again.Receipt != receipt || e.status(id).Row.Lifecycle != task.Refused {
				t.Fatal(at, "another answer after a restart", again, err)
			}
		}
		if codes[task.NotSent] == 0 || (empty > 0) != (action == task.Create) {
			t.Fatal(action, "the write was never kept back, or never after the thread", codes, empty)
		}
	}
}

func TestCreateSeesThatTheTaskBeforeHasEnded(t *testing.T) {
	e := start(t)
	e.created("first")
	if _, err := For(e.Service, allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.codex.sent() != 1 {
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
	if _, err := For(e.Service, allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.codex.sent() != 1 || len(e.rows()) != 0 {
		t.Fatal(err)
	}
}

// A lost create keeps the folder, whatever number its volume has now.
func TestALostCreateKeepsARenumberedFolder(t *testing.T) {
	e := start(t)
	e.codex.lost = "thread"
	if _, err := For(e.Service, allowed).Create(context.Background(), creating("op")); err != nil {
		t.Fatal(err)
	}
	e.stop()
	e = e.run(renumbered(e.grant))
	if _, err := For(e.Service, allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.codex.sent() != 1 {
		t.Fatal(err)
	}
}

// The turnstile does not hold back a Chat. One that starts a task in the folder
// after it was found idle is seen by the journal, where the create is stored.
func TestCreateRefusesATaskThatAChatStartsMeanwhile(t *testing.T) {
	e := start(t)
	e.onHead = func() {
		i := task.Intent{OperationID: "chat", TaskID: "chat-task", Action: task.Create, Binding: e.grant.Selection.Binding(), Parent: task.Parent{ThreadID: "thread", TurnID: "turn"}, Digest: strings.Repeat("a", 64),
			Admission: task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: "chat-task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"}}
		if _, err := e.store.Admit(context.Background(), i, 0, task.Task{ID: i.TaskID, Binding: i.Binding, Parent: i.Parent, Admission: task.ExecutionAdmission{Binding: i.Admission, State: task.AdmissionActive}, Run: task.Run{Lifecycle: task.Unknown}}); err != nil {
			t.Error(err)
		}
	}
	out, err := For(e.Service, allowed).Create(context.Background(), creating("op"))
	if !errors.Is(err, task.ErrBusy) || e.codex.sent() != 0 {
		t.Fatal("two workers in one folder", out, err)
	}
	if op, err := e.store.Lookup(context.Background(), "op"); op != nil || err != nil {
		t.Fatal("the refused create was stored", op, err)
	}
}

// The approval is renewed while the create waits. It is started under the new
// one, and told under it.
func TestCreateIsToldUnderTheGrantItWasSentWith(t *testing.T) {
	e := start(t)
	release, err := e.d.Lifetime.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	lifetime := &waiting{HandoffLifetime: e.d.Lifetime, waits: make(chan struct{})}
	e.d.Lifetime = lifetime
	go func() {
		out, err := For(e.Service, allowed).Create(context.Background(), creating("op"))
		if err == nil && out.Receipt.State != task.Known {
			err = task.ErrState
		}
		done <- err
	}()
	<-lifetime.waits
	renewed := e.grant.Selection.(selection)
	renewed.approval = "renewed"
	e.grant.Selection = renewed
	release()
	if err := <-done; err != nil || e.codex.sent() != 1 {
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

func TestCreateRequiresAKnownRevision(t *testing.T) {
	e := start(t)
	e.head = ""
	call := For(e.Service, allowed)
	out, err := call.Catalogue(context.Background(), CatalogueQuery{})
	if err != nil || out.Project == nil || out.Project.Capabilities.Create {
		t.Fatal(out, err)
	}
	command := creating("op")
	command.ExpectedRevision = ""
	if result, err := call.Create(context.Background(), command); !errors.Is(err, task.ErrUnavailable) || result != nil || e.codex.sent() != 0 {
		t.Fatal(result, err)
	}
}

func TestCreateRechecksProjectBeforeEachProviderWrite(t *testing.T) {
	for _, afterThread := range []bool{false, true} {
		e := start(t)
		withdrawn := false
		e.project = func(ctx context.Context, _ publication.AgentProject) (bool, error) {
			op, err := e.store.Lookup(ctx, "op")
			if op != nil && (!afterThread || op.Lineage.ThreadID != "") {
				withdrawn = true
			}
			return !withdrawn, err
		}
		out, err := For(e.Service, allowed).Create(context.Background(), creating("op"))
		if !errors.Is(err, task.ErrUnknown) || out != nil || len(e.codex.order) != 0 || (e.codex.sent() == 1) != afterThread {
			t.Fatal(afterThread, out, err, e.codex.sent(), e.codex.order)
		}
	}
}

func TestCreateRequiresCommandsAndTheSelectedFolderAccess(t *testing.T) {
	for _, commands := range []string{"none", "verification", "workspace", "full"} {
		for _, writable := range []bool{false, true} {
			for _, sandbox := range []string{"read-only", "workspace-write"} {
				e := start(t)
				e.grant.Sandbox = sandbox
				e.grant.ComputerGeneration = 3
				e.project = func(_ context.Context, q publication.AgentProject) (bool, error) {
					if q.Generation != 3 || q.WorkspaceID != "workspace" || q.Root != "/fixture/project" || q.Sandbox != sandbox {
						return false, task.ErrUnavailable
					}
					access := publication.AgentAccess{Allowed: true, Commands: commands, Read: true, Write: writable}
					return access.Covers(q.Sandbox), nil
				}
				call := For(e.Service, allowed)
				want := commands == "full" && (writable || sandbox == "read-only")
				list, err := call.Catalogue(context.Background(), CatalogueQuery{})
				if err != nil || list.Project == nil || !list.Project.See || list.Project.Capabilities.Create != want {
					t.Fatal(commands, writable, sandbox, list, err)
				}
				out, err := call.Create(context.Background(), creating("op"))
				if want {
					if err != nil || out == nil || out.Receipt.State != task.Known || len(e.codex.order) != 1 {
						t.Fatal(commands, writable, sandbox, out, err)
					}
				} else if err != task.ErrUnsupported || out != nil || e.codex.sent() != 0 {
					t.Fatal(commands, writable, sandbox, out, err)
				}
			}
		}
	}
}

func TestUnstartedCreateAfterGrantChange(t *testing.T) {
	for _, path := range []string{"collect", "create", "status"} {
		t.Run(path, func(t *testing.T) {
			ctx := t.Context()
			e := start(t)
			e.codex.lost = "start"
			out, err := For(e.Service, allowed).Create(ctx, creating("lost"))
			if err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal(out, err)
			}
			e.codex.lost = ""
			e.stop()
			g := e.grant
			if path != "status" {
				next := g.Selection.(selection)
				next.binding.Model = "another"
				g.Selection = next
			}
			e = e.run(g)
			release, err := e.d.Lifetime.Claim("lost", owner)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := For(e.Service, allowed).Create(ctx, creating("busy")); !errors.Is(err, task.ErrBusy) {
				t.Fatal("settled a claimed operation", err)
			}
			release()
			switch path {
			case "collect":
				e.published = task.ErrUnavailable
				if unfinished(t, e) {
					t.Fatal("kept polling an unstarted create")
				}
				e.published = nil
			case "status":
				if s := e.status(out.TaskID); s.Row.Lifecycle != task.Refused {
					t.Fatal(s)
				}
			}
			e.onHead = func() {
				if len(e.clients) != 0 {
					t.Error("opened a provider to settle an unstarted create")
				}
			}
			e.created("other")
			op, err := e.store.Lookup(ctx, "lost")
			if err != nil || !op.Settled || op.Receipt != (task.Receipt{State: task.Rejected, Code: task.NotStarted}) || e.codex.sent() != 2 {
				t.Fatal(op, err, e.codex.sent())
			}
		})
	}
}
