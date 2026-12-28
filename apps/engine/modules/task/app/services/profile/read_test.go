package profile

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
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

func claimFixture(t *testing.T) (*fixture, *fixtureSource) {
	t.Helper()
	f := newFixture(t)
	return f, &fixtureSource{f: f, selection: fixtureSelection{binding: fixtureBinding()}, snapshot: "snapshot"}
}

func TestClaimRetainsOneReadOnlyClientAndSharesItsReader(t *testing.T) {
	f, source := claimFixture(t)
	ctx := context.Background()
	for range 2 {
		out, err := f.service.Claim(ctx, ClaimCommand{Origin: ownOrigin, Source: source})
		if err != nil || out == nil || out.Reader != any("reader") {
			t.Fatal(out, err)
		}
	}
	got := f.retained(t)
	if len(f.opened) != 1 || source.calls != 1 || got.Clients[f.opened[0]] != "selected-read" || got.Read == nil || got.Read.Selected != any("selected") || got.Read.Reader != any("reader") || got.Tasks != 0 {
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
	if out, err := f.service.Claim(ctx, ClaimCommand{Origin: ownOrigin, Source: source}); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}

func TestClaimRefusesInOrderWithoutConsumingTheSlot(t *testing.T) {
	broken := errors.New("broken")
	cases := []struct {
		name, calls string
		want        error
		change      func(*fixtureSource, *ClaimCommand)
	}{
		{"unpublished", "", task.ErrIdentity, func(_ *fixtureSource, c *ClaimCommand) { c.Origin = codex.ProfileOrigin{} }},
		{"another profile", "", task.ErrIdentity, func(_ *fixtureSource, c *ClaimCommand) { c.Origin.ProfileID = "other" }},
		{"another backend", "", task.ErrIdentity, func(_ *fixtureSource, c *ClaimCommand) { c.Origin.BackendGeneration = "restarted" }},
		{"another owner", "", task.ErrIdentity, func(_ *fixtureSource, c *ClaimCommand) { c.Origin.OwnerID = "other" }},
		{"seal", "seal", broken, func(s *fixtureSource, _ *ClaimCommand) { s.sealErr = broken }},
		{"profile", "seal", task.ErrIdentity, func(s *fixtureSource, _ *ClaimCommand) { s.selection.binding.ProfileID = "other" }},
		{"authority", "seal authority", broken, func(s *fixtureSource, _ *ClaimCommand) { s.authorityErr = broken }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, source := claimFixture(t)
			command := ClaimCommand{Origin: ownOrigin, Source: source}
			c.change(source, &command)
			if out, err := f.service.Claim(context.Background(), command); out != nil || err != c.want {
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

func TestClaimFailureStaysAndOwnsItsClient(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		change  func(*fixture, *fixtureSource)
		want    error
		clients int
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
			f.selected(f.t, f.turn())
			f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return f.opened[0], nil }
		}, task.ErrUnavailable, 1},
	} {
		t.Run(name, func(t *testing.T) {
			f, source := claimFixture(t)
			c.change(f, source)
			before := len(f.opened)
			for range 2 {
				if out, err := f.service.Claim(context.Background(), ClaimCommand{Origin: ownOrigin, Source: source}); out != nil || err != c.want {
					t.Fatal(out, err)
				}
			}
			if len(f.opened) != before+1 || len(f.retained(t).Clients) != c.clients {
				t.Fatal("failed claim replaced or lost its client", len(f.opened), f.retained(t).Clients)
			}
		})
	}
}

func TestClaimSealsSourceSnapshotAndReference(t *testing.T) {
	f, source := claimFixture(t)
	ctx := context.Background()
	if _, err := f.service.Claim(ctx, ClaimCommand{Origin: ownOrigin, Source: source}); err != nil {
		t.Fatal(err)
	}
	source.snapshot = "other"
	if out, err := f.service.Claim(ctx, ClaimCommand{Origin: ownOrigin, Source: source}); out != nil || err != task.ErrIdentity {
		t.Fatal("changed publication shared the reader", out, err)
	}
}

// Unattempted states that no client of the selected read was ever attempted, so
// it is true only for an unavailable refusal of an open lifetime that has
// claimed no read.
func TestUnattemptedNeedsAnUnavailableRefusalOverAnUnclaimedLifetime(t *testing.T) {
	ctx := context.Background()
	ask := func(s *Service, q UnattemptedQuery) bool {
		t.Helper()
		out, err := s.Unattempted(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return out.Unattempted
	}
	refused := UnattemptedQuery{Failure: task.ErrUnavailable}
	f := newFixture(t)
	if !ask(f.service, refused) {
		t.Fatal("untouched lifetime reported an attempt")
	}
	for _, q := range []UnattemptedQuery{{}, {Failure: task.ErrUnknown}, {Selected: true, Failure: task.ErrUnavailable}} {
		if ask(f.service, q) {
			t.Fatal("unproved refusal reported no attempt", q)
		}
	}
	f.selected(t, f.turn())
	if !ask(f.service, refused) {
		t.Fatal("a Chat turn's client was counted as the read's")
	}
	claimed, source := claimFixture(t)
	source.reader = errors.New("broken")
	claimed.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return nil, nil }
	if _, err := claimed.service.Claim(ctx, ClaimCommand{Origin: ownOrigin, Source: source}); err != task.ErrUnavailable || ask(claimed.service, refused) {
		t.Fatal("claimed slot reported no attempt", err)
	}
	closed := newFixture(t)
	closed.closed.Store(true)
	if ask(closed.service, refused) {
		t.Fatal("closed lifetime reported no attempt")
	}
	var absent *Service
	if out, err := absent.Unattempted(ctx, refused); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}

// A lifetime that a Chat turn and the handoff already use may still refuse its
// read before any attempt. Their clients are not the read's: were they counted,
// closing the selected read would report its refusal as a failure.
func TestARefusedReadBesideOtherClientsWasNotAttempted(t *testing.T) {
	ctx := context.Background()
	f := newHandoffFixture(t)
	f.selected(t, f.turn())
	if err := f.handoff.Read(ctx, f.scope("handed"), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 2 {
		t.Fatal("the turn and the handoff each hold a client", len(f.opened))
	}
	_, err := f.service.Claim(ctx, ClaimCommand{Origin: ownOrigin, Source: &fixtureSource{f: f.fixture, sealErr: task.ErrUnavailable}})
	if err != task.ErrUnavailable {
		t.Fatal(err)
	}
	out, asked := f.service.Unattempted(ctx, UnattemptedQuery{Failure: err})
	if asked != nil || !out.Unattempted || len(f.opened) != 2 {
		t.Fatal("a read that never had a client was reported as attempted", out, asked)
	}
}

type fixtureReader struct{}

func (fixtureReader) ReadSelected(context.Context, bool) (*codex.SelectedThread, error) {
	return nil, nil
}

func readsFixture(t *testing.T, published bool) (*fixture, *fixtureSource, *Reads) {
	t.Helper()
	f, source := claimFixture(t)
	reads := &Reads{Published: published,
		Open: func() (*Service, func(store.SelectedScratch) ClaimCommand, error) {
			f.log("open")
			return f.service, func(root store.SelectedScratch) ClaimCommand {
				f.log("claim " + root.Path)
				return ClaimCommand{Origin: ownOrigin, Source: source}
			}, nil
		},
		Port: func(claimed any) clientport.SelectedReader {
			if claimed == nil {
				return nil
			}
			return fixtureReader{}
		},
	}
	return f, source, reads
}

func TestReadsOpenNothingWithoutAPublication(t *testing.T) {
	ctx := context.Background()
	f, _, reads := readsFixture(t, false)
	if source, err := reads.OpenSelected(ctx); source != nil || err != task.ErrUnavailable || len(f.calls) != 0 {
		t.Fatal(source, err, f.calls)
	}
	broken := errors.New("broken")
	reads.Published = true
	reads.Open = func() (*Service, func(store.SelectedScratch) ClaimCommand, error) { return nil, nil, broken }
	if source, err := reads.OpenSelected(ctx); source != nil || err != broken {
		t.Fatal("absent lifetime was retained", source, err)
	}
	// A lifetime returned beside an error is retained so that it gets closed.
	reads.Open = func() (*Service, func(store.SelectedScratch) ClaimCommand, error) { return f.service, nil, broken }
	source, err := reads.OpenSelected(ctx)
	if source == nil || err != broken {
		t.Fatal("opened lifetime was dropped", source, err)
	}
	if err = source.Close(ctx); err != nil || !slices.Equal(f.events, []string{"journal"}) {
		t.Fatal(err, f.events)
	}
}

func TestReadsClaimOneReadOverTheSelectedScratch(t *testing.T) {
	ctx := context.Background()
	f, source, reads := readsFixture(t, true)
	opened, err := reads.OpenSelected(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		out, err := opened.Select(ctx, store.SelectedScratch{Path: "/scratch"})
		if err != nil || out.Reader == nil || out.Unattempted {
			t.Fatal(out, err)
		}
	}
	if len(f.opened) != 1 || source.calls != 1 || !slices.Contains(f.calls, "claim /scratch") {
		t.Fatal("read was claimed twice or over another scratch", f.calls)
	}
	if err = opened.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

// Only an unavailable refusal that preceded every client attempt says so.
func TestReadsSayWhetherAClientWasAttempted(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		seal        error
		reader      error
		want        error
		unattempted bool
	}{
		"before":  {seal: task.ErrUnavailable, want: task.ErrUnavailable, unattempted: true},
		"unknown": {seal: task.ErrUnknown, want: task.ErrUnknown},
		"after":   {reader: errors.New("broken"), want: task.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			_, source, reads := readsFixture(t, true)
			source.sealErr, source.reader = c.seal, c.reader
			opened, err := reads.OpenSelected(ctx)
			if err != nil {
				t.Fatal(err)
			}
			out, err := opened.Select(ctx, store.SelectedScratch{})
			if err != c.want || out.Reader != nil || out.Unattempted != c.unattempted {
				t.Fatal(out, err)
			}
		})
	}
}
