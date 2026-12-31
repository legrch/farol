package publication

// Independent public-contract values script Computer's publication; no private
// Computer import, Store, gate or provider is used.
import (
	"context"
	"testing"

	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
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

// selected is a publication at fence three carrying one selection and exact
// read.
func selected() (*scripted, *Selection) {
	snapshot := &codexclient.AuthoritySnapshot{State: codexclient.AuthorityReady, HostGeneration: 7}
	snapshot.Selection.Binding.Model = "published"
	carried := &Selection{Codex: snapshot, Read: &publication.Read{ThreadID: "thread", TurnID: "turn"}}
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

func TestCurrentBindsOneVisitToTheRouteAndCopiesTheRead(t *testing.T) {
	ctx := context.Background()
	source, carried := selected()
	p := New(source, admitted)
	got, read, err := p.Current(ctx, "host", "/private/scratch")
	if err != nil || source.visits != 1 || got.Selection.Binding.HostID != "host" || got.Selection.ScratchRoot != "/private/scratch" || got.HostGeneration != 7 {
		t.Fatal(got, err, source.visits)
	}
	if read == nil || read == carried.Read || *read != *carried.Read || carried.Codex.Selection.ScratchRoot != "" {
		t.Fatal("the publication was shared or rewritten", read, carried)
	}
	a, ref, err := p.Authority(ctx, "host", "/private/scratch")
	if err != nil || source.visits != 2 || a != got || ref != (controlct.Reference{ThreadID: "thread", TurnID: "turn"}) {
		t.Fatal(a, ref, err)
	}
	carried.Read = nil
	if _, read, err := p.Current(ctx, "host", "/private/scratch"); err != nil || read != nil {
		t.Fatal("absent pair was invented", read, err)
	}
	if a, ref, err := p.Authority(ctx, "host", "/private/scratch"); err != task.ErrUnavailable || a != (codexclient.AuthoritySnapshot{}) || ref != (controlct.Reference{}) {
		t.Fatal("absent pair was named", a, ref, err)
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
		if got, read, err := p.Current(ctx, "host", "/private/scratch"); err != c.want || got != (codexclient.AuthoritySnapshot{}) || read != nil {
			t.Fatal(name, got, read, err)
		}
		if a, ref, err := p.Authority(ctx, "host", "/private/scratch"); err != c.want || a != (codexclient.AuthoritySnapshot{}) || ref != (controlct.Reference{}) {
			t.Fatal(name, a, ref, err)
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
		if _, _, err := p.Current(c.ctx, c.host, c.scratch); err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
	if source.visits != 0 {
		t.Fatal("a refused caller visited the publication", source.visits)
	}
	var missing *publicationct.Contract
	if _, _, err := New(missing, admitted).Current(ctx, "host", "/private/scratch"); err != task.ErrUnavailable {
		t.Fatal("a missing root was read", err)
	}
}

// A turn reads the publication afresh, so a withdrawal between two checks of
// one read is seen by the second.
func TestTurnReadsThePublicationAfresh(t *testing.T) {
	ctx := context.Background()
	source, _ := selected()
	turn := New(source, admitted).Turn(codexclient.PublishedTurn{HostID: "host", ScratchRoot: "/private/scratch"})
	if turn.HostID != "host" || turn.ScratchRoot != "/private/scratch" {
		t.Fatal("the turn's route was lost", turn)
	}
	if got, err := turn.Current(ctx, turn.HostID, turn.ScratchRoot); err != nil || got.Selection.ScratchRoot != turn.ScratchRoot {
		t.Fatal(got, err)
	}
	source.current.Revision++
	if got, err := turn.Current(ctx, turn.HostID, turn.ScratchRoot); err != task.ErrUnavailable || got != (codexclient.AuthoritySnapshot{}) {
		t.Fatal("a withdrawn publication was read again", got, err)
	}
}

// One root's reads name one source, so a lifetime's claim is shared between
// them and never with another root's.
func TestReadNamesTheRootItIsOver(t *testing.T) {
	ctx := context.Background()
	source, _ := selected()
	other, _ := selected()
	read := codexclient.ProfileRead{HostID: "host", ScratchRoot: "/private/scratch"}
	first := New(source, admitted).Read(read)
	if first.Source != any(source) || first.HostID != "host" || first.Source != New(source, admitted).Read(read).Source || first.Source == New(other, admitted).Read(read).Source {
		t.Fatal("the source does not name the root", first.Source)
	}
	if _, ref, err := first.Current(ctx, "host", "/private/scratch"); err != nil || ref != (controlct.Reference{ThreadID: "thread", TurnID: "turn"}) || source.visits != 1 || other.visits != 0 {
		t.Fatal(ref, err)
	}
}

// No contract at all refuses like the contract of a missing root.
func TestAnAbsentPublicationRefuses(t *testing.T) {
	valid := func(string) bool { return true }
	for name, p := range map[string]Publication{"zero": {}, "nil": New(nil, valid), "missing root": New((*publicationct.Contract)(nil), valid), "no rule": New(&publicationct.Contract{}, nil)} {
		if got := p.Origin(); got != (codex.ProfileOrigin{}) {
			t.Fatal(name, "has an origin", got)
		}
		if _, read, err := p.Current(context.Background(), "host", "/scratch"); read != nil || err != task.ErrUnavailable {
			t.Fatal(name, read, err)
		}
	}
}

func TestProfileCommandsNameTheRootAtSelection(t *testing.T) {
	source, _ := selected()
	p := New(source, admitted)
	origin, turn := p.Published(codexclient.PublishedTurn{})
	if origin.OwnerID != "owner" || turn.Current == nil {
		t.Fatal(origin)
	}
	source.identity.OwnerID = "other"
	claimed, read := p.Claim(codexclient.ProfileRead{})
	if claimed.OwnerID != "other" || read.Source != source {
		t.Fatal(claimed, read.Source)
	}
}
