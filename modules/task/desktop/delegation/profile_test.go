package delegation

// The profile service is real; its journal owners and client are CPU doubles.
// Nothing here opens storage or connects a provider.
import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/port"
	profilesvc "github.com/legrch/farol/modules/task/app/services/profile"
	"github.com/legrch/farol/modules/task/domain/task"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
	"github.com/legrch/farol/pkg/profile"
)

type profileTestRegistry struct {
	peer  wire.Context
	owner string
}

func (r *profileTestRegistry) Peer() wire.Context { return r.peer }
func (r *profileTestRegistry) Owner() string      { return r.owner }

var profileTestPeer = wire.Context{ProfileId: "profile", BackendGeneration: "backend"}

func TestBoundNeedsOnePeerOwnerAndRegistry(t *testing.T) {
	registry := &profileTestRegistry{profileTestPeer, "owner"}
	if !Bound(profileTestPeer, "owner", registry) {
		t.Fatal("one backend refused")
	}
	var typed *profileTestRegistry
	other := profileTestPeer
	other.BackendGeneration = "restarted"
	for name, got := range map[string]bool{
		"context": Bound(wire.Context{}, "owner", &profileTestRegistry{wire.Context{}, "owner"}),
		"owner":   Bound(profileTestPeer, "", &profileTestRegistry{profileTestPeer, ""}),
		"absent":  Bound(profileTestPeer, "owner", nil),
		"typed":   Bound(profileTestPeer, "owner", typed),
		"peer":    Bound(other, "owner", registry),
		"other":   Bound(profileTestPeer, "another", registry),
	} {
		if got {
			t.Fatal("unjoined identity accepted", name)
		}
	}
}

type profileTestChild struct {
	roots []profile.Root
	errs  []error
	reads int
}

func (c *profileTestChild) TaskRoot() (profile.Root, error) {
	n := c.reads
	c.reads++
	return c.roots[n], c.errs[n]
}

type profileTestCloser struct {
	closes int
	err    error
}

func (c *profileTestCloser) Close() error { c.closes++; return c.err }

func TestOpenChildComparesTheChildBeforeAndAfterOpening(t *testing.T) {
	root := profile.Root{Path: "/fixture/task", ProfileID: "profile", Device: 1, Inode: 2, OwnerUID: 3}
	moved := root
	moved.Inode++
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		bound  bool
		child  profileTestChild
		open   error
		code   string
		reads  int
		closes int
		joined error
	}{
		"unbound":    {false, profileTestChild{}, nil, "TASK_RUNTIME_INPUT_INVALID", 0, 0, nil},
		"unreadable": {true, profileTestChild{roots: []profile.Root{root}, errs: []error{broken}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 1, 0, nil},
		"crossed":    {true, profileTestChild{roots: []profile.Root{{ProfileID: "other"}}, errs: []error{nil}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 1, 0, nil},
		"unknown":    {true, profileTestChild{roots: []profile.Root{root}, errs: []error{nil}}, task.ErrUnknown, "TASK_RUNTIME_OUTCOME_UNKNOWN", 1, 0, nil},
		"moved":      {true, profileTestChild{roots: []profile.Root{root, moved}, errs: []error{nil, nil}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 2, 1, broken},
		"lost":       {true, profileTestChild{roots: []profile.Root{root, root}, errs: []error{nil, broken}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 2, 1, broken},
	} {
		t.Run(name, func(t *testing.T) {
			journal := &profileTestCloser{err: broken}
			child := c.child
			got, err := OpenChild(c.bound, "profile", &child, func(seen profile.Root) (*profileTestCloser, error) {
				if seen != root {
					t.Fatal("another child opened", seen)
				}
				if c.open != nil {
					return nil, c.open
				}
				return journal, nil
			})
			var failure *Failure
			if got != nil || !errors.As(err, &failure) || failure.Code != c.code {
				t.Fatal(got, err)
			}
			if child.reads != c.reads || journal.closes != c.closes || errors.Is(err, broken) != (c.joined != nil) {
				t.Fatal("changed child kept its journal or lost an error", child.reads, journal.closes, err)
			}
		})
	}
	var absent *profileTestChild
	if _, err := OpenChild(true, "profile", absent, func(profile.Root) (*profileTestCloser, error) {
		t.Fatal("absent child opened")
		return nil, nil
	}); err == nil {
		t.Fatal("absent child admitted")
	}
	journal := &profileTestCloser{}
	child := &profileTestChild{roots: []profile.Root{root, root}, errs: []error{nil, nil}}
	got, err := OpenChild(true, "profile", child, func(profile.Root) (*profileTestCloser, error) { return journal, nil })
	if err != nil || got != journal || journal.closes != 0 {
		t.Fatal(got, err)
	}
}

type profileTestSelection struct{ binding task.Binding }

func (s profileTestSelection) Binding() task.Binding { return s.binding }
func (profileTestSelection) Follows() bool           { return false }

type profileTestClient struct{ closes int }

func (c *profileTestClient) Close(context.Context) error { c.closes++; return nil }

type profileTestClients struct{ client *profileTestClient }

func (c profileTestClients) Open(port.ProfileSelection, func(context.Context, task.Binding) error, func(context.Context, task.Intent) error) (port.ProfileClient, error) {
	return c.client, nil
}

type profileTestParent struct{}

func (profileTestParent) RecheckParent(context.Context, task.Parent) error { return nil }

type profileTestLifetime struct {
	*profilesvc.Service
	client  *profileTestClient
	retired []string
	turn    port.ProfileTurn
}

// profileTestNew is one composed lifetime with a turn it admits.
func profileTestNew(t *testing.T) *profileTestLifetime {
	t.Helper()
	f := delegationTestSetup(t, task.Codex)
	l := &profileTestLifetime{client: &profileTestClient{}}
	l.Service = profilesvc.New(profilesvc.Dependencies{OwnerID: "owner", ProfileID: "profile", Bound: func() bool { return true },
		Journal: &taskrepo.Profile{Journal: f.journal, Retire: func() error { l.retired = append(l.retired, "journal"); return nil }},
		Clients: profileTestClients{l.client}, Gate: &sync.Mutex{}, Closed: &atomic.Bool{},
		Chats: func(string) (port.ProfileChat, error) {
			return port.ProfileChat{Admission: func() (func(task.Parent) (port.ProfileParent, error), error) {
				return func(task.Parent) (port.ProfileParent, error) { return profileTestParent{}, nil }, nil
			}}, nil
		},
		Missing: Missing, Refuse: Refuse, Classify: RuntimeFailure})
	l.turn = port.ProfileTurn{Scope: port.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"},
		Selection: profileTestSelection{f.provider.binding}, Authority: f.provider, ChatHandle: "chat", Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"}}
	return l
}

func TestSelectComposesTheFacadeInsideSelection(t *testing.T) {
	ctx := context.Background()
	refuse := func(port.SelectedJournal, port.ProfileClient, port.Authority) (*Ingress, error) {
		t.Fatal("refused selection composed a facade")
		return nil, nil
	}
	g, err := Select(ctx, false, nil, port.ProfileTurn{}, refuse)
	delegationTestFailure(t, err, "TASK_RUNTIME_INPUT_INVALID")
	if g != nil {
		t.Fatal(g)
	}
	// A lifetime that was never composed is unavailable, not a refused input.
	if g, err = Select(ctx, true, nil, port.ProfileTurn{}, refuse); g != nil || err != task.ErrUnavailable {
		t.Fatal(g, err)
	}
	l := profileTestNew(t)
	broken := errors.New("broken")
	g, err = Select(ctx, true, l.Service, l.turn, func(port.SelectedJournal, port.ProfileClient, port.Authority) (*Ingress, error) {
		return &Ingress{}, broken
	})
	if g != nil || err != broken {
		t.Fatal("failed composition published a facade", g, err)
	}
	built := delegationTestNew(t, delegationTestSetup(t, task.Codex).selected(t, 1))
	g, err = Select(ctx, true, l.Service, l.turn, func(route port.SelectedJournal, client port.ProfileClient, authority port.Authority) (*Ingress, error) {
		if Missing(route) || client != port.ProfileClient(l.client) || Missing(authority) || authority == l.turn.Authority {
			t.Fatal("facade composed outside the selection", route, client, authority)
		}
		return built, nil
	})
	if err != nil || g != built {
		t.Fatal(g, err)
	}
}

func TestRetireClosesOnlyAPresentLifetime(t *testing.T) {
	ctx := context.Background()
	if err := Retire(ctx, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := Retire(ctx, true, nil); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	l := profileTestNew(t)
	if err := Retire(ctx, true, l.Service); err != nil || !slices.Equal(l.retired, []string{"journal"}) {
		t.Fatal(err, l.retired)
	}
}

func TestHeldReadsOnlyAPresentHolder(t *testing.T) {
	type holder struct{ value *int }
	value := 1
	read := func(h *holder) *int { return h.value }
	if Held(&holder{&value}, read) != &value || Held(nil, read) != nil {
		t.Fatal("holder was not read, or an absent one was")
	}
}
