package profile

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
	if got := f.selector.turns[out.HandleID].turn; got.Selection != in.Selection {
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
