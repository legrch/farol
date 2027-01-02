package publication

// Independent public-contract values script Computer's publication; no private
// Computer import, Store, gate or provider is used.

import (
	"context"
	"testing"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

type scripted struct {
	identity publicationpeer.Identity
	absent   bool
	current  publicationpeer.Current
	// incomplete is the contract's refusal after the visit it made.
	incomplete error
	visits     int
	// visited changes the root during a visit.
	visited func()
}

func (s *scripted) Identity(context.Context) (publicationpeer.Identity, bool) {
	return s.identity, !s.absent
}

func (s *scripted) WithCurrent(_ context.Context, inspect func(publicationpeer.Current) error) error {
	s.visits++
	if err := inspect(s.current); err != nil {
		return err
	}
	if s.visited != nil {
		s.visited()
	}
	return s.incomplete
}

func admitted(id string) bool { return id == "host" }

// selected is a publication at fence three carrying one selection.
func selected() (*scripted, *Selection) {
	snapshot := &selectionclient.AuthoritySnapshot{
		State:          selectionclient.AuthorityReady,
		HostGeneration: 7,
	}
	snapshot.Selection.Binding.Model = "published"
	carried := &Selection{Codex: snapshot}
	return &scripted{identity: publicationpeer.Identity{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
	},
		current: publicationpeer.Current{
			Published: true,
			Fence:     "3",
			Revision:  3,
			Carried:   carried,
		}}, carried
}

// No contract at all refuses like the contract of a missing root.
func TestAnAbsentPublicationRefuses(t *testing.T) {
	valid := func(string) bool { return true }
	for name, p := range map[string]Client{
		"zero":         {},
		"nil":          New(nil, valid),
		"missing root": New((*publicationpeer.Server)(nil), valid),
		"no rule":      New(&publicationpeer.Server{}, nil),
	} {
		if got := p.Origin(); got != (codex.ProfileOrigin{}) {
			t.Fatal(name, "has an origin", got)
		}
		if _, err := p.Current(context.Background(), "host", "/scratch"); err != domain.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}

func TestCurrentBindsOneVisitToTheRoute(t *testing.T) {
	ctx := context.Background()
	source, carried := selected()
	p := New(source, admitted)
	got, err := p.Current(ctx, "host", "/private/scratch")
	if err != nil || source.visits != 1 || got.Selection.Binding.HostID != "host" || got.Selection.ScratchRoot != "/private/scratch" || got.HostGeneration != 7 {
		t.Fatal(got, err, source.visits)
	}
	if carried.Codex.Selection.ScratchRoot != "" {
		t.Fatal("the publication was rewritten", carried)
	}
}

func TestCurrentRefusesEachUnreadableVisit(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(*scripted)
		want   error
	}{
		// A refused root is judged before the carried value is used.
		"unknown": {func(s *scripted) {
			s.current = publicationpeer.Current{
				Unknown:   true,
				Exhausted: true,
			}
		}, domain.ErrUnknown},
		"unknown-carried": {func(s *scripted) { s.current.Unknown = true }, domain.ErrUnknown},
		"exhausted":       {func(s *scripted) { s.current.Exhausted, s.current.Carried = true, nil }, domain.ErrUnavailable},
		"withdrawing":     {func(s *scripted) { s.current.Withdrawing = true }, domain.ErrUnavailable},
		"unpublished": {func(s *scripted) {
			s.current = publicationpeer.Current{Revision: 3}
		}, domain.ErrUnavailable},
		"without-task-selection": {func(s *scripted) { s.current.Carried = &Selection{} }, domain.ErrUnavailable},
		"foreign-value":          {func(s *scripted) { s.current.Carried = "foreign" }, domain.ErrUnavailable},
		"replaced":               {func(s *scripted) { s.current.Revision++ }, domain.ErrUnavailable},
		"incomplete":             {func(s *scripted) { s.incomplete = publicationpeer.ErrUnavailable }, domain.ErrUnavailable},
	} {
		source, _ := selected()
		c.change(source)
		p := New(source, admitted)
		if got, err := p.Current(ctx, "host", "/private/scratch"); err != c.want || got != (selectionclient.AuthoritySnapshot{}) {
			t.Fatal(name, got, err)
		}
	}
}

func TestCurrentRefusesBeforeAVisit(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	source, _ := selected()
	p := New(source, admitted)
	for name, c := range map[string]struct {
		ctx     context.Context
		host    string
		scratch string
	}{
		"context":   {nil, "host", "/private/scratch"},
		"cancelled": {cancelled, "host", "/private/scratch"},
		"host":      {ctx, "other", "/private/scratch"},
		"scratch":   {ctx, "host", "/"},
	} {
		if _, err := p.Current(c.ctx, c.host, c.scratch); err != domain.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
	if source.visits != 0 {
		t.Fatal("a refused caller visited the publication", source.visits)
	}
	var missing *publicationpeer.Server
	if _, err := New(missing, admitted).Current(ctx, "host", "/private/scratch"); err != domain.ErrUnavailable {
		t.Fatal("a missing root was read", err)
	}
}
