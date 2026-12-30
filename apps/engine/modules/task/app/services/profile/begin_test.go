package profile

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestBeginCreatesIndependentScopeAfterTheSelectedGrant(t *testing.T) {
	f := newSelectorFixture(t)
	f.calls = nil
	out, err := f.start().Begin(context.Background(), f.beginCommand())
	if err != nil || out.HandleID != "handle-1" || f.calls[2] != "recheck" {
		t.Fatal(out, err, f.calls)
	}
	want := task.CurrentBinding{OwnerID: "owner", SessionID: "id-1", TaskID: "id-2", TaskEpoch: 1, ParticipantID: "id-3", TurnID: "id-4"}
	got := f.selector.turns["handle-1"]
	if got.turn.Scope != want || got.route != repo.SelectedJournal(f.routes[0]) {
		t.Fatal(got.turn.Scope)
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
		"authority": {func(f *selectorFixture, c *BeginCommand) { f.authority = nil }, "TASK_RUNTIME_AUTHORITY_UNAVAILABLE", nil},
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
			out, err := f.start().Begin(ctx, command)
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
	start := f.start()
	start.Source.(*publishedFixture).missing = true
	out, err := start.Begin(context.Background(), BeginCommand{ChatHandle: "chat", Parent: absent.Parent})
	wantCode(t, err, "TASK_RUNTIME_INPUT_INVALID")
	if out != nil || len(f.selector.turns) != 0 {
		t.Fatal("absent selection published", out)
	}
	wantCode(t, f.selector.Ready(nil), "TASK_RUNTIME_INPUT_INVALID")
	if err := f.selector.Ready(cancelled); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}

// publishedFixture answers Follow once per call and records what it was given.
type publishedFixture struct {
	f            *selectorFixture
	followErr    error
	constructErr error
	missing      bool
	follows      int
	available    error
}

func (p *publishedFixture) Follow(ctx context.Context, available func(context.Context) error) (client.ProfileSelection, func() (client.ProfileAuthority, error), error) {
	p.follows++
	p.available = available(ctx)
	if p.followErr != nil {
		return nil, nil, p.followErr
	}
	selected := p.f.turn().Selection
	if p.missing {
		selected = (*fixtureSelection)(nil)
	}
	return selected, func() (client.ProfileAuthority, error) { return p.f.authority, p.constructErr }, nil
}

// ownOrigin names the profile, backend and owner of the fixture's lifetime.
var ownOrigin = codex.ProfileOrigin{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner"}

func TestPublishedRefusesAWithdrawnLifetimeThenAForeignPublication(t *testing.T) {
	f := newSelectorFixture(t)
	ctx := context.Background()
	source := &publishedFixture{f: f}
	in := f.turn()
	start := Start{Selector: f.selector, Origin: ownOrigin, Source: source}
	command := BeginCommand{ChatHandle: "chat", Parent: in.Parent}
	out, err := start.Begin(ctx, command)
	if err != nil || source.follows != 1 || source.available != nil {
		t.Fatal(out, err, source.available)
	}
	if got := f.selector.turns[out.HandleID].turn; got.Selection != in.Selection {
		t.Fatal("published selection lost", got)
	} else if _, joined := got.Authority.(*Source); !joined {
		t.Fatal("published authority was not joined to its parent")
	}
	// A command built for another lifetime is not this one's, whoever built it.
	foreign := start
	source.follows = 0
	for _, origin := range []codex.ProfileOrigin{
		{},
		{ProfileID: "other", BackendGeneration: "generation", OwnerID: "owner"},
		{ProfileID: "profile", BackendGeneration: "restarted", OwnerID: "owner"},
		{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "other"},
	} {
		foreign.Origin = origin
		_, err = foreign.Begin(ctx, command)
		wantClassified(t, err, task.ErrIdentity)
	}
	if source.follows != 0 {
		t.Fatal("a foreign publication was read", source.follows)
	}
	broken := errors.New("broken")
	source.constructErr = broken
	_, err = start.Begin(ctx, command)
	wantClassified(t, err, broken)
	source.constructErr = nil
	source.followErr = broken
	_, err = start.Begin(ctx, command)
	wantClassified(t, err, broken)
	_, err = start.Begin(nil, command)
	wantCode(t, err, "TASK_RUNTIME_INPUT_INVALID")
	f.closed.Store(true)
	source.follows = 0
	if out, err = foreign.Begin(ctx, command); out != nil || err != task.ErrUnavailable || source.follows != 0 {
		t.Fatal("closed lifetime read a publication", out, err)
	}
}
