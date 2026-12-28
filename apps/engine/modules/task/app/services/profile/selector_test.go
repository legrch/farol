package profile

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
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
		Surface: func(ctx context.Context, turn capability.ProfileTurn) (string, error) {
			if f.refused != nil {
				return "", f.refused
			}
			chosen := &turn
			if f.retain != nil {
				chosen = f.retain(turn)
			}
			if chosen != nil {
				if _, err := f.service.Select(ctx, f.command(*chosen)); err != nil {
					return "", err
				}
			}
			f.published = append(f.published, turn)
			if f.onPublish != nil {
				f.onPublish()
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

func (f *selectorFixture) beginCommand() BeginCommand {
	in := f.turn()
	return BeginCommand{Selection: in.Selection, Authority: in.Authority, ChatHandle: in.ChatHandle, Parent: in.Parent}
}

// completed begins a turn and settles its journal the way a finished dispatch does.
func (f *selectorFixture) completed(t *testing.T) (string, *fixtureRoute) {
	t.Helper()
	out, err := f.selector.Begin(context.Background(), f.beginCommand())
	if err != nil {
		t.Fatal(err)
	}
	route := f.routes[len(f.routes)-1]
	f.settle(route, f.published[len(f.published)-1])
	return out.HandleID, route
}

func (f *selectorFixture) settle(route *fixtureRoute, turn capability.ProfileTurn) {
	b := turn.Scope
	route.state = &repo.Snapshot{Revision: 1, Task: task.Task{ID: b.TaskID, Binding: turn.Selection.Binding(), Parent: turn.Parent, DispatchID: "dispatch",
		Lifecycle: task.Completed, Reference: task.Reference{ThreadID: "thread", TurnID: "provider-turn"},
		Admission: task.ExecutionAdmission{State: task.AdmissionClosed, Binding: task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}}}}
}

func (f *selectorFixture) turns(t *testing.T) map[string]RetainedSelection {
	t.Helper()
	out, err := f.selector.Turns(context.Background(), TurnsQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return out.Turns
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

func TestBeginCreatesIndependentScopeAfterTheSelectedGrant(t *testing.T) {
	f := newSelectorFixture(t)
	f.calls = nil
	out, err := f.selector.Begin(context.Background(), f.beginCommand())
	if err != nil || out.HandleID != "handle-1" || f.calls[0] != "recheck" {
		t.Fatal(out, err, f.calls)
	}
	want := task.CurrentBinding{OwnerID: "owner", SessionID: "id-1", TaskID: "id-2", TaskEpoch: 1, ParticipantID: "id-3", TurnID: "id-4"}
	got := f.turns(t)["handle-1"]
	if got.Turn.Scope != want || got.Route != repo.SelectedJournal(f.routes[0]) {
		t.Fatal(got.Turn.Scope)
	}
}

func TestBeginRefusals(t *testing.T) {
	broken := errors.New("broken")
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, c := range map[string]struct {
		change func(*selectorFixture, *BeginCommand)
		code   string
		raw    error
	}{
		"authority": {func(_ *selectorFixture, c *BeginCommand) { c.Authority = nil }, "TASK_RUNTIME_AUTHORITY_UNAVAILABLE", nil},
		"grant":     {func(f *selectorFixture, _ *BeginCommand) { f.authority.recheck = broken }, "classified", nil},
		"identity":  {func(f *selectorFixture, _ *BeginCommand) { f.idErr = broken }, "TASK_RUNTIME_UNAVAILABLE", nil},
		"chat":      {func(_ *selectorFixture, c *BeginCommand) { c.ChatHandle = "missing" }, "classified", nil},
		"surface":   {func(f *selectorFixture, _ *BeginCommand) { f.refused = broken }, "", broken},
		"closed":    {func(f *selectorFixture, _ *BeginCommand) { f.closed.Store(true) }, "", task.ErrUnavailable},
		"unselected": {func(f *selectorFixture, _ *BeginCommand) {
			f.retain = func(capability.ProfileTurn) *capability.ProfileTurn { return nil }
		}, "TASK_RUNTIME_OWNER_UNAVAILABLE", nil},
		"sibling": {func(f *selectorFixture, _ *BeginCommand) {
			f.retain = func(turn capability.ProfileTurn) *capability.ProfileTurn {
				turn.Scope.TurnID = "sibling"
				return &turn
			}
		}, "TASK_RUNTIME_OWNER_UNAVAILABLE", nil},
		"late": {func(f *selectorFixture, _ *BeginCommand) { f.onPublish = func() { f.closed.Store(true) } }, "TASK_RUNTIME_OWNER_UNAVAILABLE", nil},
		"full": {func(f *selectorFixture, _ *BeginCommand) {
			for n := range maxSelections {
				f.selector.turns[strconv.Itoa(n)] = nil
			}
		}, "TASK_RUNTIME_UNAVAILABLE", nil},
		"address": {func(f *selectorFixture, _ *BeginCommand) { f.selector.turns["handle-1"] = &selection{} }, "TASK_RUNTIME_UNAVAILABLE", nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSelectorFixture(t)
			command := f.beginCommand()
			c.change(f, &command)
			before := len(f.selector.turns)
			out, err := f.selector.Begin(ctx, command)
			if out != nil || len(f.selector.turns) != before {
				t.Fatal("refused selection published", out)
			}
			if c.raw != nil {
				if err != c.raw {
					t.Fatal(err)
				}
				return
			}
			wantCode(t, err, c.code)
		})
	}
	f := newSelectorFixture(t)
	absent := f.turn()
	out, err := f.selector.Begin(context.Background(), BeginCommand{Selection: (*fixtureSelection)(nil), Authority: absent.Authority, ChatHandle: "chat", Parent: absent.Parent})
	wantCode(t, err, "TASK_RUNTIME_INPUT_INVALID")
	if out != nil || len(f.selector.turns) != 0 {
		t.Fatal("absent selection published", out)
	}
	wantCode(t, f.selector.Ready(nil), "TASK_RUNTIME_INPUT_INVALID")
	if err := f.selector.Ready(cancelled); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}

func TestCurrentBuildsAuthorityOnlyForAnAcceptedSelection(t *testing.T) {
	f := newSelectorFixture(t)
	ctx := context.Background()
	in := f.turn()
	built := 0
	command := CurrentCommand{Selection: in.Selection, ChatHandle: "chat", Parent: in.Parent, Authority: func() (client.ProfileAuthority, error) {
		built++
		return f.authority, nil
	}}
	out, err := f.selector.Current(ctx, command)
	if err != nil || built != 1 {
		t.Fatal(out, err)
	}
	if source, ok := f.turns(t)[out.HandleID].Turn.Authority.(*Source); !ok || source.parent == nil {
		t.Fatal("current selection lost its parent join")
	}
	broken := errors.New("broken")
	refused := command
	refused.Authority = func() (client.ProfileAuthority, error) { return nil, broken }
	_, err = f.selector.Current(ctx, refused)
	wantClassified(t, err, broken)
	refused = command
	refused.ChatHandle = "missing"
	_, err = f.selector.Current(ctx, refused)
	wantClassified(t, err, task.ErrIdentity)
	f.closed.Store(true)
	if _, err = f.selector.Current(ctx, command); err != task.ErrUnavailable || built != 2 {
		t.Fatal("closed lifetime built an authority", err, built)
	}
}

func TestContinueSelectsTheNextScopeOfACompletedDispatchOnce(t *testing.T) {
	f := newSelectorFixture(t)
	handle, _ := f.completed(t)
	f.onPublish = func() { f.settleNext() }
	out, err := f.follow(handle)
	if err != nil {
		t.Fatal(err)
	}
	first, next := f.turns(t)[handle].Turn, f.turns(t)[out.HandleID].Turn
	want := first.Scope
	want.TaskEpoch, want.TurnID = 2, next.Scope.TurnID
	if next.Scope != want || next.Scope.TurnID == first.Scope.TurnID {
		t.Fatal("follow-up changed original identity", next.Scope)
	}
	_, err = f.follow(handle)
	wantClassified(t, err, task.ErrState)
}

func TestTurnsListsOnlyIssuedAddresses(t *testing.T) {
	f := newSelectorFixture(t)
	handle, _ := f.completed(t)
	f.onPublish = f.settleNext
	reads, pending := 0, -1
	// The second completed read is the last step before the follow-up is issued.
	f.onRead = func() {
		if reads++; reads == 2 {
			pending = len(f.turns(t))
		}
	}
	out, err := f.follow(handle)
	if err != nil {
		t.Fatal(err)
	}
	if pending != 1 {
		t.Fatal("provisional address observed", pending)
	}
	if turns := f.turns(t); len(turns) != 2 || turns[out.HandleID].Route == nil {
		t.Fatal("issued follow-up not observed", len(turns))
	}
}

// settleNext keeps the follow-up's route answering with the original state.
func (f *selectorFixture) settleNext() {
	f.settle(f.routes[len(f.routes)-1], f.published[len(f.published)-1])
}

func TestContinueRefusals(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		change func(*selectorFixture, *fixtureRoute, *ContinueCommand)
		cause  error
		code   string
		raw    error
	}{
		"handle-id":   {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.HandleID = "" }, task.ErrInvalid, "", nil},
		"dispatch-id": {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.DispatchID = "" }, task.ErrInvalid, "", nil},
		"chat-id":     {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.ChatHandle = "" }, task.ErrInvalid, "", nil},
		"handle":      {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.HandleID = "other" }, task.ErrState, "", nil},
		"chat":        {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.ChatHandle = "other" }, task.ErrIdentity, "", nil},
		"overflow": {func(f *selectorFixture, _ *fixtureRoute, c *ContinueCommand) {
			f.selector.turns[c.HandleID].turn.Scope.TaskEpoch = ^uint64(0)
		}, task.ErrState, "", nil},
		"unqualified": {func(f *selectorFixture, _ *fixtureRoute, c *ContinueCommand) {
			f.selector.turns[c.HandleID].turn.Selection = fixtureSelection{binding: fixtureBinding()}
		}, task.ErrUnsupported, "", nil},
		"grant":    {func(f *selectorFixture, _ *fixtureRoute, _ *ContinueCommand) { f.authority.recheck = broken }, broken, "", nil},
		"read":     {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) { r.errs["read"] = broken }, broken, "", nil},
		"no-state": {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) { r.state = nil }, task.ErrNotFound, "", nil},
		"pending":  {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) { r.state.Pending = "open" }, task.ErrUnknown, "", nil},
		"dispatch": {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.DispatchID = "other" }, task.ErrIdentity, "", nil},
		"running":  {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) { r.state.Task.Lifecycle = task.Running }, task.ErrState, "", nil},
		"open": {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			r.state.Task.Admission.State = task.AdmissionActive
		}, task.ErrState, "", nil},
		"known-unreadable": {func(f *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			f.unreadable, r.errs["read"] = true, broken
		}, nil, "TASK_RUNTIME_UNAVAILABLE", nil},
		"identity": {func(f *selectorFixture, _ *fixtureRoute, _ *ContinueCommand) { f.idErr = broken }, nil, "TASK_RUNTIME_UNAVAILABLE", nil},
		"surface":  {func(f *selectorFixture, _ *fixtureRoute, _ *ContinueCommand) { f.refused = broken }, nil, "", broken},
		"moved": {func(f *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			f.onPublish = func() { f.settleNext(); r.state.Revision++ }
		}, task.ErrUnknown, "", nil},
		"unreadable": {func(f *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			f.onPublish = func() { f.settleNext(); r.errs["read"] = broken }
		}, task.ErrUnknown, "", nil},
		"closed-after": {func(f *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			reads := 0
			f.onRead = func() {
				if reads++; reads == 2 {
					f.closed.Store(true)
				}
			}
		}, task.ErrUnknown, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSelectorFixture(t)
			handle, route := f.completed(t)
			command := ContinueCommand{HandleID: handle, DispatchID: "dispatch", ChatHandle: "chat"}
			c.change(f, route, &command)
			out, err := f.selector.Continue(context.Background(), command)
			if out != nil {
				t.Fatal("unqualified scope published", out)
			}
			switch {
			case c.raw != nil:
				if err != c.raw {
					t.Fatal(err)
				}
			case c.code != "":
				wantCode(t, err, c.code)
			default:
				wantClassified(t, err, c.cause)
			}
			if record := f.selector.turns[handle]; record.advanced || record.selecting {
				t.Fatal("failed follow-up consumed the original address")
			}
			if turns := f.turns(t); len(turns) != 1 || turns[handle].Route != repo.SelectedJournal(route) {
				t.Fatal("observation returned a handle that was never issued", len(turns))
			}
		})
	}
}

func TestContinueRunsOneAtATimePerAddress(t *testing.T) {
	f := newSelectorFixture(t)
	handle, _ := f.completed(t)
	var nested error
	f.onPublish = func() {
		f.settleNext()
		f.onPublish = nil
		_, nested = f.follow(handle)
	}
	if _, err := f.follow(handle); err != nil {
		t.Fatal(err)
	}
	wantClassified(t, nested, task.ErrState)
	if len(f.published) != 2 {
		t.Fatal("concurrent selection duplicated a facade")
	}
}

func TestContinueRebindsOnlyTheParentOfACurrentSelection(t *testing.T) {
	f := newSelectorFixture(t)
	in := f.turn()
	out, err := f.selector.Current(context.Background(), CurrentCommand{Selection: in.Selection, ChatHandle: "chat", Parent: in.Parent, Authority: func() (client.ProfileAuthority, error) { return f.authority, nil }})
	if err != nil {
		t.Fatal(err)
	}
	f.settle(f.routes[0], f.published[0])
	f.onPublish = f.settleNext
	next, err := f.follow(out.HandleID)
	if err != nil {
		t.Fatal(err)
	}
	first := f.turns(t)[out.HandleID].Turn.Authority.(*Source)
	renewed := f.turns(t)[next.HandleID].Turn.Authority.(*Source)
	if first == renewed || first.selection != renewed.selection || first.parent == renewed.parent {
		t.Fatal("follow-up kept a stale parent or replaced the grant")
	}
}

// publishedFixture answers Follow once per call and records what it was given.
type publishedFixture struct {
	f         *selectorFixture
	followErr error
	follows   int
	available error
}

func (p *publishedFixture) Follow(ctx context.Context, available func(context.Context) error) (client.ProfileSelection, func() (client.ProfileAuthority, error), error) {
	p.follows++
	p.available = available(ctx)
	if p.followErr != nil {
		return nil, nil, p.followErr
	}
	return p.f.turn().Selection, func() (client.ProfileAuthority, error) { return p.f.authority, nil }, nil
}

// ownOrigin names the profile, backend and owner of the fixture's lifetime.
var ownOrigin = codex.ProfileOrigin{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner"}

func TestPublishedRefusesAWithdrawnLifetimeThenAForeignPublication(t *testing.T) {
	f := newSelectorFixture(t)
	ctx := context.Background()
	source := &publishedFixture{f: f}
	in := f.turn()
	command := PublishedCommand{Origin: ownOrigin, Source: source, ChatHandle: "chat", Parent: in.Parent}
	out, err := f.selector.Published(ctx, command)
	if err != nil || source.follows != 1 || source.available != nil {
		t.Fatal(out, err, source.available)
	}
	if got := f.turns(t)[out.HandleID].Turn; got.Selection != in.Selection {
		t.Fatal("published selection lost", got)
	} else if _, joined := got.Authority.(*Source); !joined {
		t.Fatal("published authority was not joined to its parent")
	}
	// A command built for another lifetime is not this one's, whoever built it.
	foreign := command
	source.follows = 0
	for _, origin := range []codex.ProfileOrigin{
		{},
		{ProfileID: "other", BackendGeneration: "generation", OwnerID: "owner"},
		{ProfileID: "profile", BackendGeneration: "restarted", OwnerID: "owner"},
		{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "other"},
	} {
		foreign.Origin = origin
		_, err = f.selector.Published(ctx, foreign)
		wantClassified(t, err, task.ErrIdentity)
	}
	if source.follows != 0 {
		t.Fatal("a foreign publication was read", source.follows)
	}
	broken := errors.New("broken")
	source.followErr = broken
	_, err = f.selector.Published(ctx, command)
	wantClassified(t, err, broken)
	_, err = f.selector.Published(nil, command)
	wantCode(t, err, "TASK_RUNTIME_INPUT_INVALID")
	f.closed.Store(true)
	source.follows = 0
	if out, err = f.selector.Published(ctx, foreign); out != nil || err != task.ErrUnavailable || source.follows != 0 {
		t.Fatal("closed lifetime read a publication", out, err)
	}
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
			func() error { _, err := absent.Begin(ctx, BeginCommand{}); return err },
			func() error { _, err := absent.Current(ctx, CurrentCommand{}); return err },
			func() error { _, err := absent.Published(ctx, PublishedCommand{}); return err },
			func() error { _, err := absent.Continue(ctx, ContinueCommand{}); return err },
		} {
			if err := call(); err != task.ErrInvalid {
				t.Fatal(err)
			}
		}
	}
}
