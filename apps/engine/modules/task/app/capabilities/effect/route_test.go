package effect_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// connector is the party of a connector without a saved route.
func (e *engine) connector() capabilityport.HandoffParty {
	return e.Party(handofffixture.Allowed)
}

// change asks one message, continue or stop.
func (e *engine) change(action task.Action, taskID, dispatchID, operation string) (task.Receipt, error) {
	sent := handofffixture.Following(action, taskID, dispatchID, operation)
	if action != task.Cancel {
		return e.Effects.Follow(context.Background(), capabilityport.FollowParams{
			Party:  e.connector(),
			Effect: sent,
		})
	}
	stopped, err := e.Effects.Stop(context.Background(), capabilityport.StopParams{
		Party:  e.connector(),
		Effect: handofffixture.Stopping(taskID, dispatchID, operation),
	})
	return stopped.Receipt, err
}

// ready is a task to ask the action of: a running one, or an ended one for a
// continue. No saved route is left.
func ready(t *testing.T, action task.Action) (*engine, *handofffixture.Ways, string) {
	t.Helper()
	e := start(t)
	id := e.Created("op")
	if action == task.Continue {
		e.Codex.End("op", task.Completed, "")
	}
	return e, e.Ways(), id
}

var actions = []task.Action{task.Message, task.Continue, task.Cancel}

func TestAChangeReachesTheSecondProjectUnderItsFolderAndID(t *testing.T) {
	made, _, second := handofffixture.Elsewhere(t)
	e := &engine{made}
	w := e.Ways()
	for _, step := range []struct {
		action    task.Action
		dispatch  string
		operation string
		begin     bool
	}{{task.Message, "second", "steer", true}, {task.Continue, "second", "next", true}, {task.Cancel, "next", "stop", false}} {
		if step.action == task.Continue {
			e.Codex.End("second", task.Completed, "")
		}
		looks, sent := w.Looks(), e.Codex.Sent()
		receipt, err := e.change(step.action, second, step.dispatch, step.operation)
		if err != nil || receipt.State != task.Known || e.Codex.Sent() != sent+1 {
			t.Fatal(step.action, receipt, err)
		}
		last := e.Codex.Dispatched[sent]
		if last.Binding.ProjectID != "another" || last.Binding.Writer.Path != "/fixture/other" || !slices.Equal(w.Begins[looks:], []bool{step.begin}) {
			t.Fatal(step.action, last.Binding, w.Begins[looks:])
		}
	}
	found, err := e.Store.FindTask(context.Background(), second)
	if err != nil || found.Task.Admission().Binding.TaskEpoch != 2 {
		t.Fatal("a continue keeps the epoch", found, err)
	}
}

func TestAChangeThatMayNotBeMadeStoresAndSendsNothing(t *testing.T) {
	for _, action := range actions {
		for name, c := range map[string]struct {
			refuse func(*engine, *handofffixture.Ways)
			want   error
			looks  int
		}{
			"Full access off": {func(_ *engine, w *handofffixture.Ways) {
				w.Missing = func(task.Binding) error { return domain.ErrFullAccess }
			}, domain.ErrFullAccess, 1},
			"folder read-only": {func(_ *engine, w *handofffixture.Ways) {
				w.Missing = func(task.Binding) error { return domain.ErrAgentWorkspace }
			}, domain.ErrAgentWorkspace, 1},
			"participant read-only": {func(e *engine, _ *handofffixture.Ways) {
				e.Project = func(context.Context, publication.AgentProject) (bool, error) { return false, nil }
			}, domain.ErrUnsupported, 1},
			"folder withdrawn": {func(_ *engine, w *handofffixture.Ways) {
				w.Refused["/fixture/project"] = domain.ErrAgentWorkspace
			}, domain.ErrNotFound, 0},
			"folder hidden from the caller": {func(e *engine, _ *handofffixture.Ways) {
				e.Project = func(context.Context, publication.AgentProject) (bool, error) { return false, domain.ErrAgentWorkspace }
			}, domain.ErrNotFound, 0},
			"reading refused": {func(_ *engine, w *handofffixture.Ways) {
				w.Refused["/fixture/project"] = domain.ErrState
			}, domain.ErrUnavailable, 0},
		} {
			e, w, id := ready(t, action)
			c.refuse(e, w)
			stored, sent := e.Bytes(), e.Codex.Sent()
			if _, err := e.change(action, id, "op", "refused"); !errors.Is(err, c.want) {
				t.Fatal(action, name, err)
			}
			if w.Looks() != c.looks || e.Codex.Sent() != sent || !bytes.Equal(stored, e.Bytes()) {
				t.Fatal(action, name, w.Looks(), e.Codex.Sent())
			}
		}
	}
}

func TestATaskThatIsNotTheOwnersIsAbsent(t *testing.T) {
	for _, action := range actions {
		e, w, _ := ready(t, action)
		if _, err := e.change(action, "t-000000000000000000000000", "op", "refused"); !errors.Is(err, domain.ErrNotFound) || w.Looks() != 0 {
			t.Fatal(action, err, w.Looks())
		}
	}
}

func TestAStopWithoutARunningServerStartsNoneAndStoresNothing(t *testing.T) {
	e, w, id := ready(t, task.Cancel)
	w.Missing = func(task.Binding) error { return &domain.CodexFailure{Code: codex.DaemonUnavailable} }
	stored := e.Bytes()
	_, err := e.change(task.Cancel, id, "op", "stop")
	var failure *domain.CodexFailure
	if !errors.As(err, &failure) || failure.Code != codex.DaemonUnavailable {
		t.Fatal(err)
	}
	if !slices.Equal(w.Begins, []bool{false}) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(w.Begins, e.Codex.Sent())
	}
}

func TestAnOperationIsSentOnceAndItsIDNamesNoOther(t *testing.T) {
	for _, action := range actions {
		e, _, id := ready(t, action)
		for range 2 {
			if receipt, err := e.change(action, id, "op", "once"); err != nil || receipt.State != task.Known || e.Codex.Sent() != 2 {
				t.Fatal(action, receipt, err, e.Codex.Sent())
			}
		}
		if _, err := e.change(action, "t-000000000000000000000000", "op", "once"); !errors.Is(err, domain.ErrConflict) || e.Codex.Sent() != 2 {
			t.Fatal(action, "another task", err)
		}
		if action == task.Cancel {
			continue
		}
		other := handofffixture.Following(action, id, "op", "once")
		other.Message = "something else"
		if _, err := e.Effects.Follow(context.Background(), capabilityport.FollowParams{
			Party:  e.connector(),
			Effect: other,
		}); !errors.Is(err, domain.ErrConflict) || e.Codex.Sent() != 2 {
			t.Fatal(action, "another message", err)
		}
	}
}

func TestAStoredStopWhoseCodexIsGoneIsUnknown(t *testing.T) {
	e, w, id := ready(t, task.Cancel)
	if _, err := e.change(task.Cancel, id, "op", "stop"); err != nil {
		t.Fatal(err)
	}
	w.Missing = func(task.Binding) error { return &domain.CodexFailure{Code: codex.DaemonUnavailable} }
	if _, err := e.change(task.Cancel, id, "op", "stop"); !errors.Is(err, domain.ErrUnknown) || e.Codex.Sent() != 2 || w.Begins[len(w.Begins)-1] {
		t.Fatal(err, w.Begins)
	}
}

// moving is the agents' grant with something that happens around it.
type moving struct {
	capabilityport.AgentGrants
	before func(*publication.Candidate) error
	after  func()
}

func (m moving) Execute(ctx context.Context, candidate publication.Candidate) (*capabilityport.HandoffGrant, error) {
	if err := m.before(&candidate); err != nil {
		return nil, err
	}
	grant, err := m.AgentGrants.Execute(ctx, candidate)
	m.after()
	return grant, err
}

func TestAChangeAfterTheLookStoresOrSendsNothing(t *testing.T) {
	for _, action := range actions {
		for name, c := range map[string]struct {
			before func(*publication.Candidate) error
			stale  bool
			want   error
		}{
			"server replaced before the grant": {
				before: func(*publication.Candidate) error { return domain.ErrIdentity },
				want:   domain.ErrUnavailable,
			},
			"another binding is granted": {
				before: func(c *publication.Candidate) error {
					c.Binding.ProjectID = "another"
					return nil
				},
				want: domain.ErrIdentity,
			},
			"publication changed before the write": {before: func(*publication.Candidate) error { return nil }, stale: true},
		} {
			e, w, id := ready(t, action)
			e.Agency.AgentGrants = moving{w, c.before, func() {
				if c.stale {
					w.Stale = domain.ErrIdentity
				}
			}}
			sent, stored := e.Codex.Sent(), e.Bytes()
			receipt, err := e.change(action, id, "op", "moved")
			if e.Codex.Sent() != sent {
				t.Fatal(action, name, "sent")
			}
			if c.stale {
				if err == nil && receipt.State != task.Rejected {
					t.Fatal(action, name, receipt)
				}
				continue
			}
			if !errors.Is(err, c.want) || !bytes.Equal(stored, e.Bytes()) {
				t.Fatal(action, name, err)
			}
		}
	}
}

func TestALookThatOutlivesTheExecutionStoresNothing(t *testing.T) {
	for _, action := range actions {
		e, w, id := ready(t, action)
		w.Slow = true
		// The reserve to settle in is taken off, which leaves the look very little.
		budgeted, err := handofffixture.Deadlines().Effect(context.Background(), strconv.FormatInt(time.Now().Add(2100*time.Millisecond).UnixMilli(), 10))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := budgeted.Context, budgeted.Cancel
		stored, sent := e.Bytes(), e.Codex.Sent()
		if action == task.Cancel {
			_, err = e.Effects.Stop(ctx, capabilityport.StopParams{
				Party:  e.connector(),
				Effect: handofffixture.Stopping(id, "op", "slow"),
			})
		} else {
			_, err = e.Effects.Follow(ctx, capabilityport.FollowParams{
				Party:  e.connector(),
				Effect: handofffixture.Following(action, id, "op", "slow"),
			})
		}
		cancel()
		if err == nil || w.Outlived || e.Codex.Sent() != sent || !bytes.Equal(stored, e.Bytes()) {
			t.Fatal(action, err, w.Outlived)
		}
	}
}

func TestAContinueRefusesAFolderThatAnotherTaskHolds(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	e.Codex.End("op", task.Completed, "")
	e.Created("beside")
	e.Ways()
	stored := e.Bytes()
	if _, err := e.change(task.Continue, id, "op", "next"); !errors.Is(err, domain.ErrBusy) || e.Codex.Sent() != 2 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(err, e.Codex.Sent())
	}
}

// linked is a running task whose writer is a worktree apart from its project,
// under its saved route. An agent reaches no such binding.
func linked(t *testing.T) (*engine, *handofffixture.Ways, string) {
	t.Helper()
	e := start(t)
	chosen := e.Grant.Selection.(handofffixture.Selection)
	chosen.Bound.Writer.Path, chosen.Bound.Writer.Inode = "/fixture/worktree", "4"
	e.Grant.Selection = chosen
	creation := handofffixture.Creating("op")
	creation.ProjectID = handofffixture.ProjectID(chosen.Bound)
	created, err := e.Effects.Create(context.Background(), capabilityport.CreateParams{
		Party:    e.connector(),
		Creation: creation,
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.TaskID
	w := e.Ways()
	w.Missing = func(task.Binding) error { return domain.ErrIdentity }
	return e, w, id
}

func TestALinkedWorktreeIsChangedAndReplayedOverItsSavedRoute(t *testing.T) {
	e, w, id := linked(t)
	e.Published = nil
	for range 2 {
		for _, step := range []struct {
			action    task.Action
			operation string
		}{{task.Message, "steer"}, {task.Cancel, "stop"}} {
			if receipt, err := e.change(step.action, id, "op", step.operation); err != nil || receipt.State != task.Known {
				t.Fatal(step.action, receipt, err)
			}
		}
	}
	if e.Codex.Sent() != 3 || w.Looks() != 0 {
		t.Fatal(e.Codex.Sent(), w.Looks())
	}
	// Without the route its replay cannot be told.
	e.Published = domain.ErrUnavailable
	for _, step := range []struct {
		action    task.Action
		operation string
	}{{task.Message, "steer"}, {task.Cancel, "stop"}} {
		if _, err := e.change(step.action, id, "op", step.operation); !errors.Is(err, domain.ErrUnknown) || e.Codex.Sent() != 3 {
			t.Fatal(step.action, err)
		}
	}
}

func TestALinkedWorktreeWithoutItsRouteIsRefused(t *testing.T) {
	for _, action := range []task.Action{task.Message, task.Cancel} {
		e, _, id := linked(t)
		stored := e.Bytes()
		if _, err := e.change(action, id, "op", "refused"); !errors.Is(err, domain.ErrIdentity) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
			t.Fatal(action, err)
		}
	}
}
