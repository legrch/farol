package publication

// Independent public-contract values script Computer's publication; no private
// Computer import, Store, gate or provider is used.
import (
	"context"
	"testing"

	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

type scripted struct {
	identity publicationct.Identity
	absent   bool
	current  publicationct.Current
	// incomplete is the contract's refusal after the visit it made.
	incomplete error
	visits     int
	// visited changes the root during a visit.
	visited func()
}

func (s *scripted) Identity(context.Context) (publicationct.Identity, bool) {
	return s.identity, !s.absent
}

func (s *scripted) WithCurrent(_ context.Context, inspect func(publicationct.Current) error) error {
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
	snapshot := &codexclient.AuthoritySnapshot{State: codexclient.AuthorityReady, HostGeneration: 7}
	snapshot.Selection.Binding.Model = "published"
	carried := &Selection{Codex: snapshot}
	return &scripted{identity: publicationct.Identity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner"},
		current: publicationct.Current{Published: true, Fence: "3", Revision: 3, Carried: carried}}, carried
}

func TestOriginNamesThePublicationAsItIsNow(t *testing.T) {
	source, _ := selected()
	p := New(source, admitted)
	own := codex.ProfileOrigin{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner"}
	if got := p.Origin(); got != own {
		t.Fatal("wrong origin", got)
	}
	source.identity.OwnerID, own.OwnerID = "other", "other"
	if got := p.Origin(); got != own {
		t.Fatal("the origin was kept instead of read", got)
	}
	source.absent = true
	var missing *publicationct.Contract
	for _, absent := range []Publication{p, New(missing, admitted), New(nil, admitted)} {
		if got := absent.Origin(); got != (codex.ProfileOrigin{}) {
			t.Fatal("an absent publication has an origin", got)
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
			s.current = publicationct.Current{Unknown: true, Exhausted: true}
		}, task.ErrUnknown},
		"unknown-carried": {func(s *scripted) { s.current.Unknown = true }, task.ErrUnknown},
		"exhausted":       {func(s *scripted) { s.current.Exhausted, s.current.Carried = true, nil }, task.ErrUnavailable},
		"withdrawing":     {func(s *scripted) { s.current.Withdrawing = true }, task.ErrUnavailable},
		"unpublished": {func(s *scripted) {
			s.current = publicationct.Current{Revision: 3}
		}, task.ErrUnavailable},
		"without-task-selection": {func(s *scripted) { s.current.Carried = &Selection{} }, task.ErrUnavailable},
		"foreign-value":          {func(s *scripted) { s.current.Carried = "foreign" }, task.ErrUnavailable},
		"replaced":               {func(s *scripted) { s.current.Revision++ }, task.ErrUnavailable},
		"incomplete":             {func(s *scripted) { s.incomplete = publicationct.ErrUnavailable }, task.ErrUnavailable},
	} {
		source, _ := selected()
		c.change(source)
		p := New(source, admitted)
		if got, err := p.Current(ctx, "host", "/private/scratch"); err != c.want || got != (codexclient.AuthoritySnapshot{}) {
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
		ctx           context.Context
		host, scratch string
	}{
		"context":   {nil, "host", "/private/scratch"},
		"cancelled": {cancelled, "host", "/private/scratch"},
		"host":      {ctx, "other", "/private/scratch"},
		"scratch":   {ctx, "host", "/"},
	} {
		if _, err := p.Current(c.ctx, c.host, c.scratch); err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
	if source.visits != 0 {
		t.Fatal("a refused caller visited the publication", source.visits)
	}
	var missing *publicationct.Contract
	if _, err := New(missing, admitted).Current(ctx, "host", "/private/scratch"); err != task.ErrUnavailable {
		t.Fatal("a missing root was read", err)
	}
}

// No contract at all refuses like the contract of a missing root.
func TestAnAbsentPublicationRefuses(t *testing.T) {
	valid := func(string) bool { return true }
	for name, p := range map[string]Publication{"zero": {}, "nil": New(nil, valid), "missing root": New((*publicationct.Contract)(nil), valid), "no rule": New(&publicationct.Contract{}, nil)} {
		if got := p.Origin(); got != (codex.ProfileOrigin{}) {
			t.Fatal(name, "has an origin", got)
		}
		if _, err := p.Current(context.Background(), "host", "/scratch"); err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}
