package profile

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type fixtureSource struct {
	f                                    *fixture
	selection                            fixtureSelection
	snapshot                             string
	sealErr, authorityErr, check, reader error
	calls                                int
	grant                                func(context.Context, task.Binding) error
	fence                                func(context.Context) error
}

func (s *fixtureSource) Seal(context.Context) (clientport.ProfileSeal, error) {
	s.f.log("seal")
	if s.sealErr != nil {
		return clientport.ProfileSeal{}, s.sealErr
	}
	return clientport.ProfileSeal{Selection: s.selection, Source: "source", Snapshot: s.snapshot, Selected: "selected",
		Authority: func(fence func(context.Context) error) (func(context.Context, task.Binding) error, error) {
			s.f.log("authority")
			s.fence = fence
			if s.authorityErr != nil {
				return nil, s.authorityErr
			}
			return func(context.Context, task.Binding) error { s.f.log("check"); return s.check }, nil
		},
		Reader: func(_ clientport.ProfileClient, grant func(context.Context, task.Binding) error) (any, error) {
			s.f.held()
			s.calls++
			s.grant = grant
			if s.reader != nil {
				return nil, s.reader
			}
			return "reader", nil
		},
	}, nil
}

// ownOrigin names the profile, backend and owner of the fixture's lifetime.
var ownOrigin = codex.ProfileOrigin{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner"}

func claimFixture(t *testing.T) (*fixture, *fixtureSource) {
	t.Helper()
	f := newFixture(t)
	return f, &fixtureSource{f: f, selection: fixtureSelection{binding: fixtureBinding()}, snapshot: "snapshot"}
}

func TestClaimRetainsOneReadOnlyClientAndSharesItsReader(t *testing.T) {
	f, source := claimFixture(t)
	ctx := context.Background()
	for range 2 {
		read := Read{Lifetime: f.service, Origin: ownOrigin, Source: source}
		out, err := read.Claim(ctx, ClaimCommand{})
		if err != nil || out == nil || read.Reader != any("reader") {
			t.Fatal(out, err)
		}
	}
	got := f.retained(t)
	if len(f.opened) != 1 || source.calls != 1 || got.Clients[0] != "selected-read" || got.Read == nil || !got.Read.Ready || f.service.read.selected != "selected" || f.service.read.reader != "reader" || got.Tasks != 0 {
		t.Fatal("read selection replaced or adopted ownership", got)
	}
	if err := f.dispatch(ctx, task.Intent{}); err != task.ErrUnsupported {
		t.Fatal("read client acquired dispatch authority", err)
	}
	f.calls = nil
	if err := source.grant(ctx, fixtureBinding()); err != nil || len(f.calls) != 1 || f.calls[0] != "check" {
		t.Fatal(err, f.calls)
	}
	// The fence handed to the current read and the grant both follow Close.
	if _, err := f.service.Close(ctx, CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	if source.fence(ctx) != task.ErrUnavailable || source.grant(ctx, fixtureBinding()) != task.ErrUnavailable {
		t.Fatal("closed lifetime still granted")
	}
	if out, err := (&Read{Lifetime: f.service, Origin: ownOrigin, Source: source}).Claim(ctx, ClaimCommand{}); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}

func TestClaimRefusesInOrderWithoutConsumingTheSlot(t *testing.T) {
	broken := errors.New("broken")
	cases := []struct {
		name, calls string
		want        error
		change      func(*fixtureSource, *Read)
	}{
		{"unpublished", "", task.ErrIdentity, func(_ *fixtureSource, c *Read) { c.Origin = codex.ProfileOrigin{} }},
		{"another profile", "", task.ErrIdentity, func(_ *fixtureSource, c *Read) { c.Origin.ProfileID = "other" }},
		{"another backend", "", task.ErrIdentity, func(_ *fixtureSource, c *Read) { c.Origin.BackendGeneration = "restarted" }},
		{"another owner", "", task.ErrIdentity, func(_ *fixtureSource, c *Read) { c.Origin.OwnerID = "other" }},
		{"seal", "seal", broken, func(s *fixtureSource, _ *Read) { s.sealErr = broken }},
		{"profile", "seal", task.ErrIdentity, func(s *fixtureSource, _ *Read) { s.selection.binding.ProfileID = "other" }},
		{"authority", "seal authority", broken, func(s *fixtureSource, _ *Read) { s.authorityErr = broken }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, source := claimFixture(t)
			command := Read{Lifetime: f.service, Origin: ownOrigin, Source: source}
			c.change(source, &command)
			if out, err := command.Claim(context.Background(), ClaimCommand{}); out != nil || err != c.want {
				t.Fatal(out, err)
			}
			got := ""
			for n, call := range f.calls {
				if n > 0 {
					got += " "
				}
				got += call
			}
			if got != c.calls || len(f.opened) != 0 || f.retained(t).Read != nil {
				t.Fatal("refusal consumed the slot", got)
			}
		})
	}
}

func TestClaimFailureStaysAndClosesOnlyItsUnregisteredClient(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		change func(*fixture, *fixtureSource)
		want   error
		closes int
	}{
		"unknown-factory": {func(f *fixture, _ *fixtureSource) {
			f.open = func(client clientport.ProfileClient) (clientport.ProfileClient, error) {
				return client, task.ErrUnknown
			}
		}, task.ErrUnknown, 1},
		"failed-factory": {func(f *fixture, _ *fixtureSource) {
			f.open = func(client clientport.ProfileClient) (clientport.ProfileClient, error) { return client, broken }
		}, task.ErrUnavailable, 1},
		"absent": {func(f *fixture, _ *fixtureSource) {
			f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return nil, nil }
		}, task.ErrUnavailable, 0},
		"reader": {func(_ *fixture, s *fixtureSource) { s.reader = broken }, task.ErrUnavailable, 1},
		"crossed": {func(f *fixture, _ *fixtureSource) {
			held := newHandoffOver(f.t, f)
			if _, err := held.run(f.t, held.scope("task"), task.Create); err != nil {
				f.t.Fatal(err)
			}
			f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return f.opened[0], nil }
		}, task.ErrUnavailable, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f, source := claimFixture(t)
			c.change(f, source)
			before := len(f.opened)
			for range 2 {
				if out, err := (&Read{Lifetime: f.service, Origin: ownOrigin, Source: source}).Claim(context.Background(), ClaimCommand{}); out != nil || err != c.want {
					t.Fatal(out, err)
				}
			}
			if len(f.opened) != before+1 || len(f.retained(t).Clients) != before || f.opened[before].closes != c.closes || f.opened[0].closes != c.closes {
				t.Fatal("failed claim replaced or lost its client", len(f.opened), f.retained(t).Clients)
			}
		})
	}
}

func TestClaimSealsSourceSnapshotAndReference(t *testing.T) {
	f, source := claimFixture(t)
	ctx := context.Background()
	if _, err := (&Read{Lifetime: f.service, Origin: ownOrigin, Source: source}).Claim(ctx, ClaimCommand{}); err != nil {
		t.Fatal(err)
	}
	source.snapshot = "other"
	if out, err := (&Read{Lifetime: f.service, Origin: ownOrigin, Source: source}).Claim(ctx, ClaimCommand{}); out != nil || err != task.ErrIdentity {
		t.Fatal("changed publication shared the reader", out, err)
	}
}
