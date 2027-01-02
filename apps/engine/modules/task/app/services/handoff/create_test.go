package handoff

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	handoffcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/handoff"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestCreateRepeatedConcurrentlyStartsOneWorker(t *testing.T) {
	e := start(t)
	var wait sync.WaitGroup
	for range 16 {
		wait.Go(func() {
			out, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("op"))
			if err == nil && out.Receipt.State != task.Known || err != nil && !errors.Is(err, capabilityport.ErrHandoffHeld) {
				t.Error("neither the receipt nor in progress", out, err)
			}
		})
	}
	wait.Wait()
	if e.Codex.Sent() != 1 || len(e.rows()) != 1 {
		t.Fatal("dispatches", e.Codex.Sent())
	}
}

func TestCreateWithALostAnswerStaysUnknownAndIsNeverSentAgain(t *testing.T) {
	e := start(t)
	e.Codex.Lost = "thread"
	for range 3 {
		out, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("op"))
		if err != nil || !out.Accepted || out.Receipt.State != task.Uncertain || out.DispatchID != "" || e.Codex.Sent() != 1 {
			t.Fatal(out, err, e.Codex.Sent())
		}
		if s := e.status(out.TaskID); s.Row.Pending != task.Create || s.Row.Lifecycle != task.Unknown || s.Capabilities != (task.Capabilities{}) {
			t.Fatal("an unknown outcome was settled", s)
		}
		if _, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("second")); !errors.Is(err, domain.ErrBusy) || e.Codex.Sent() != 1 {
			t.Fatal("a second worker beside an unknown one", err)
		}
		e = e.restart()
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
			id := e.TaskID("op")
			if action == task.Continue {
				id = e.created("before")
				e.Codex.End("before", task.Completed, "")
			}
			turns, asked := len(e.Codex.Order), 0
			asking = false
			caller := func(context.Context) error {
				if op, err := e.Store.FindOperation(context.Background(), "op"); err != nil || op == nil || op.Settled {
					return err
				}
				if asked++; asked > at && !asking {
					asking = true
					return domain.ErrUnavailable
				}
				return nil
			}
			var receipt task.Receipt
			var err error
			if action == task.Create {
				command := creating("op")
				var out *CreateHandoffResult
				if out, err = e.call(caller).CreateHandoff(context.Background(), command); err == nil {
					receipt = out.Receipt
				}
			} else {
				command := ContinueHandoffCommand(following(id, "before", "op"))
				var out *ContinueHandoffResult
				if out, err = e.call(caller).ContinueHandoff(context.Background(), command); err == nil {
					receipt = out.Receipt
				}
			}
			if err != nil || receipt.State == task.Uncertain || (receipt.State == task.Known) != (len(e.Codex.Order) > turns) || e.status(id).Row.Pending != "" {
				t.Fatal(action, at, receipt, err)
			}
			if receipt.State == task.Known {
				continue
			}
			codes[receipt.Code]++
			if action == task.Continue {
				if out, err := e.call(handofffixture.Allowed).ContinueHandoff(context.Background(), ContinueHandoffCommand(following(id, "before", "next"))); err != nil || out.Receipt.State != task.Known {
					t.Fatal(at, "the task takes no turn", out, err)
				}
				continue
			}
			if e.Codex.Sent() == 1 {
				empty++
			}
			e.created("next")
			e.Codex.End("next", task.Completed, "")
			e = e.restart()
			if again, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("op")); err != nil || again.Receipt != receipt || e.status(id).Row.Lifecycle != task.Refused {
				t.Fatal(at, "another answer after a restart", again, err)
			}
		}
		if codes[task.NotSent] == 0 || (empty > 0) != (action == task.Create) {
			t.Fatal(action, "the write was never kept back, or never after the thread", codes, empty)
		}
	}
}

func TestCreateRequiresAKnownRevision(t *testing.T) {
	e := start(t)
	e.Revision = ""
	call := e.call(handofffixture.Allowed)
	out, err := call.ReadCatalogue(context.Background())
	if err != nil || len(out.Projects) != 1 || out.Projects[0].Capabilities.Create {
		t.Fatal(out, err)
	}
	command := creating("op")
	command.ExpectedRevision = ""
	if result, err := call.CreateHandoff(context.Background(), command); !errors.Is(err, domain.ErrUnavailable) || result != nil || e.Codex.Sent() != 0 {
		t.Fatal(result, err)
	}
}

func TestCreateRequiresCommandsAndTheSelectedFolderAccess(t *testing.T) {
	for _, commands := range []string{"none", "verification", "workspace", "full"} {
		for _, writable := range []bool{false, true} {
			for _, sandbox := range []string{"read-only", "workspace-write"} {
				e := start(t)
				e.Grant.Sandbox = sandbox
				e.Grant.ComputerGeneration = 3
				// An agent writes, whatever sandbox the saved route has.
				e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
					if q.Generation != 3 || q.WorkspaceID != "workspace" || q.Root != "/fixture/project" || q.Sandbox != publication.AgentSandbox {
						return false, domain.ErrUnavailable
					}
					access := publication.AgentAccess{
						Allowed:  true,
						Commands: commands,
						Read:     true,
						Write:    writable,
					}
					return access.Covers(q.Sandbox), nil
				}
				call := e.call(handofffixture.Allowed)
				want := commands == "full" && writable
				list, err := call.ReadCatalogue(context.Background())
				listed := err == nil && len(list.Projects) == 1 && list.Projects[0].See && list.Projects[0].Capabilities.Create
				if err != nil || listed != want || len(list.Projects) != 0 != want {
					t.Fatal(commands, writable, sandbox, list, err)
				}
				out, err := call.CreateHandoff(context.Background(), creating("op"))
				if want {
					if err != nil || out == nil || out.Receipt.State != task.Known || len(e.Codex.Order) != 1 {
						t.Fatal(commands, writable, sandbox, out, err)
					}
				} else if err != domain.ErrUnsupported || out != nil || e.Codex.Sent() != 0 {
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
			e.Codex.Lost = "start"
			out, err := e.call(handofffixture.Allowed).CreateHandoff(ctx, creating("lost"))
			if err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal(out, err)
			}
			e.Codex.Lost = ""
			e.Stop()
			g := e.Grant
			if path != "status" {
				next := g.Selection.(handofffixture.Selection)
				next.Bound.Model = "another"
				g.Selection = next
			}
			e = e.run(g)
			release, err := e.Served.Claim(capabilityport.ClaimParams{
				OperationID: "lost",
				Caller:      handofffixture.Allowed,
			})
			if err != nil {
				t.Fatal(err)
			}
			busy := creating("busy")
			busy.ProjectID = handofffixture.ProjectID(e.Grant.Selection.Binding())
			if _, err := e.call(handofffixture.Allowed).CreateHandoff(ctx, busy); !errors.Is(err, domain.ErrBusy) {
				t.Fatal("settled a claimed operation", err)
			}
			release()
			switch path {
			case "collect":
				e.Published = domain.ErrUnavailable
				if unfinished(t, e) {
					t.Fatal("kept polling an unstarted create")
				}
				e.Published = nil
			case "status":
				if s := e.status(out.TaskID); s.Row.Lifecycle != task.Refused {
					t.Fatal(s)
				}
			}
			e.OnHead = func() {
				if len(e.Clients) != 0 {
					t.Error("opened a provider to settle an unstarted create")
				}
			}
			other := creating("other")
			other.ProjectID = busy.ProjectID
			if out, err := e.call(handofffixture.Allowed).CreateHandoff(ctx, other); err != nil || out.Receipt.State != task.Known {
				t.Fatal(out, err)
			}
			op, err := e.Store.FindOperation(ctx, "lost")
			if err != nil || !op.Settled || op.Receipt != (task.Receipt{
				State: task.Rejected,
				Code:  task.NotStarted,
			}) || e.Codex.Sent() != 2 {
				t.Fatal(op, err, e.Codex.Sent())
			}
		})
	}
}

// The folder is one, whatever the policy a worker was started under.
func TestCreateRefusesASecondWorkerInTheFolderUnderAnotherPolicy(t *testing.T) {
	e := start(t)
	e.created("first")
	chosen := e.Grant.Selection.(handofffixture.Selection)
	chosen.Bound.ConfigDigest = strings.Repeat("b", 64)
	e.Grant.Selection = chosen
	second := creating("second")
	second.ProjectID = handofffixture.ProjectID(chosen.Bound)
	if _, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), second); !errors.Is(err, domain.ErrBusy) || e.Codex.Sent() != 1 || len(e.rows()) != 0 {
		t.Fatal(err)
	}
}

// collected is one connector slot over a real run whose reader collects.
type collected struct {
	*Service
	run  *handoffcap.Capability
	over func(capabilityport.HandoffSlot) *Service
}

func collecting(t *testing.T, e *engine, slot *slotted) collected {
	t.Helper()
	grant, err := e.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	grants := handofffixture.Fixed{Grant: *grant}
	run := handoffcap.New(handoffcap.Deps{
		Rights: task.HandoffRights{
			See:    true,
			Create: true,
		},
		Clock: e,
		// The pause is that of the reader.
		Deadlines: createDeadline(e.Compressed(10 * time.Second)),
		Lifetime:  e,
		Agents:    idle,
		Daemon:    idle,
		Discovery: idle,
		Open:      createOpener(func(launched func()) (capabilityport.HandoffParts, error) { return e.Ports(grants, launched), nil }),
	})
	t.Cleanup(func() {
		if err := run.Retire(context.Background()); err != nil {
			t.Error(err)
		}
	})
	d := Deps{
		Rights: task.HandoffRights{
			See:    true,
			Create: true,
		},
		Run:       run,
		Grants:    grants,
		Budget:    handofffixture.Deadlines(),
		Revisions: e,
		Clock:     e,
		Deadlines: createDeadline(e.Compressed(10 * time.Second)),
	}
	over := func(slot capabilityport.HandoffSlot) *Service {
		own := d
		own.Slot = slot
		return New(own)
	}
	return collected{over(slot.slot()), run, over}
}

func TestCollectAfterCallerLeaves(t *testing.T) {
	for _, when := range []string{"before acknowledgement", "after acknowledgement"} {
		t.Run(when, func(t *testing.T) {
			e, slot := start(t), &slotted{}
			c := collecting(t, e, slot)
			ctx := context.Background()
			if when == "before acknowledgement" {
				e.Codex.Lost = "turn"
				e.Codex.Began = func() { slot.withdrawn.Store(true) }
			} else {
				slot.asked = func() {
					if op, err := e.Store.FindOperation(ctx, "op"); err == nil && op != nil && op.Settled {
						slot.withdrawn.Store(true)
					}
				}
			}
			cmd := creating("op")
			cmd.DeadlineMillis = deadline()
			if out, err := c.CreateHandoff(ctx, cmd); out != nil || !errors.Is(err, domain.ErrUnknown) {
				t.Fatal(out, err)
			}
			e.Codex.End("op", task.Completed, "saved")
			e.Answered("saved")
			if out, err := c.ReadHandoffResult(ctx, ReadHandoffResultCommand{
				TaskID:     e.TaskID("op"),
				DispatchID: "op",
			}); err == nil || out != nil {
				t.Fatal("withdrawn slot read a saved answer", out, err)
			}
		})
	}
}

// idleOwner is an owner that has nothing to end.
type idleOwner struct{}

func (idleOwner) Close(context.Context) error { return nil }

var idle idleOwner

type createDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)

func (f createDeadline) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return f(ctx, end)
}

func (createDeadline) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, limit)
}

type createOpener func(func()) (capabilityport.HandoffParts, error)

func (f createOpener) Open(launched func()) (capabilityport.HandoffParts, error) {
	return f(launched)
}
