package profile

import (
	"context"
	"strconv"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type selectorFixture struct {
	*fixture
	selector  *Selector
	ids       int
	idErr     error
	published []capability.ProfileTurn
	refused   error
	onPublish func()
	// retain alters what the surface selects; nil selects the published turn.
	retain func(capability.ProfileTurn) *capability.ProfileTurn
}

func newSelectorFixture(t *testing.T) *selectorFixture {
	t.Helper()
	f := &selectorFixture{fixture: newFixture(t)}
	var gate sync.Mutex
	selector, err := NewSelector(f.service, SelectorDependencies{Gate: &gate,
		NewID: func() (string, error) {
			f.ids++
			return "id-" + strconv.Itoa(f.ids), f.idErr
		},
		ValidID: func(v string) bool { return v != "" },
		Surface: func(ctx context.Context, turn capability.ProfileTurn, confirm func() error) (string, error) {
			if f.refused != nil {
				return "", f.refused
			}
			chosen := &turn
			if f.retain != nil {
				chosen = f.retain(turn)
			}
			if chosen != nil {
				if _, err := f.selection(*chosen).Select(ctx, SelectCommand{}); err != nil {
					return "", err
				}
			}
			f.published = append(f.published, turn)
			if f.onPublish != nil {
				f.onPublish()
			}
			if confirm != nil {
				if err := confirm(); err != nil {
					return "", err
				}
			}
			return "handle-" + strconv.Itoa(len(f.published)), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.selector = selector
	return f
}

func (f *selectorFixture) start() Start {
	return Start{Selector: f.selector, Origin: ownOrigin, Source: &publishedFixture{f: f}}
}

func (f *selectorFixture) beginCommand() BeginCommand {
	in := f.turn()
	return BeginCommand{ChatHandle: in.ChatHandle, Parent: in.Parent}
}

// completed begins a turn and settles its journal the way a finished dispatch does.
func (f *selectorFixture) completed(t *testing.T) (string, *fixtureRoute) {
	t.Helper()
	out, err := f.start().Begin(context.Background(), f.beginCommand())
	if err != nil {
		t.Fatal(err)
	}
	route := f.routes[len(f.routes)-1]
	f.settle(route, f.published[len(f.published)-1])
	return out.HandleID, route
}

func (f *selectorFixture) settle(route *fixtureRoute, turn capability.ProfileTurn) {
	b := turn.Scope
	route.state = &repo.Snapshot{Revision: 1, Task: task.Task{ID: b.TaskID, Binding: turn.Selection.Binding(), Parent: turn.Parent, Admission: task.ExecutionAdmission{State: task.AdmissionClosed, Binding: task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}}, Run: task.Run{DispatchID: "dispatch", Lifecycle: task.Completed, Reference: task.Reference{ThreadID: "thread", TurnID: "provider-turn"}}}}
}

func (f *selectorFixture) follow(handle string) (*ContinueResult, error) {
	return f.selector.Continue(context.Background(), ContinueCommand{HandleID: handle, DispatchID: "dispatch", ChatHandle: "chat"})
}

func TestNewSelectorNeedsAnOpenLifetime(t *testing.T) {
	if s, err := NewSelector(nil, SelectorDependencies{}); s != nil || err != task.ErrUnavailable {
		t.Fatal(s, err)
	}
	f := newFixture(t)
	f.closed.Store(true)
	s, err := NewSelector(f.service, SelectorDependencies{})
	if s != nil {
		t.Fatal("selector over a closed lifetime")
	}
	wantCode(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
}

func TestSelectorThatWasNeverBuiltRefusesEverySelection(t *testing.T) {
	ctx := context.Background()
	for _, absent := range []*Selector{nil, {}} {
		//nolint:staticcheck // A nil context is one of the refused inputs.
		if err := absent.Ready(nil); err != task.ErrInvalid {
			t.Fatal(err)
		}
		if err := absent.Ready(ctx); err != task.ErrInvalid {
			t.Fatal(err)
		}
		for _, call := range []func() error{
			func() error { _, err := (Start{Selector: absent}).Begin(ctx, BeginCommand{}); return err },
			func() error { _, err := absent.Continue(ctx, ContinueCommand{}); return err },
		} {
			if err := call(); err != task.ErrInvalid {
				t.Fatal(err)
			}
		}
	}
}
