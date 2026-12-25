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

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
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
		// A journal that was released leaves a plain refusal behind.
		"released": {true, profileTestChild{roots: []profile.Root{root, moved}, errs: []error{nil, nil}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 2, 1, nil},
	} {
		t.Run(name, func(t *testing.T) {
			journal := &profileTestCloser{err: c.joined}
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
			// Only the plain failure answers whether it refused.
			if _, plain := err.(*Failure); plain == (c.joined != nil) {
				t.Fatalf("%T %v", err, err)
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

func (c profileTestClients) Open(clientport.ProfileSelection, func(context.Context, task.Binding) error, func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	return c.client, nil
}

type profileTestParent struct{}

func (profileTestParent) RecheckParent(context.Context, task.Parent) error { return nil }

type profileTestLifetime struct {
	*profilesvc.Service
	client  *profileTestClient
	retired []string
	turn    capability.ProfileTurn
}

// profileTestNew is one composed lifetime with a turn it admits.
func profileTestNew(t *testing.T) *profileTestLifetime {
	t.Helper()
	f := delegationTestSetup(t, task.Codex)
	l := &profileTestLifetime{client: &profileTestClient{}}
	l.Service = profilesvc.New(profilesvc.Dependencies{OwnerID: "owner", ProfileID: "profile", Bound: func() bool { return true },
		Journal: &taskrepo.Profile{Journal: f.journal, Retire: func() error { l.retired = append(l.retired, "journal"); return nil }},
		Clients: profileTestClients{l.client}, Gate: &sync.Mutex{}, Closed: &atomic.Bool{},
		Chats: func(string) (peerport.ProfileChat, error) {
			return peerport.ProfileChat{Admission: func() (func(task.Parent) (peerport.ProfileParent, error), error) {
				return func(task.Parent) (peerport.ProfileParent, error) { return profileTestParent{}, nil }, nil
			}}, nil
		},
		Missing: Missing, Refuse: Refuse, Classify: RuntimeFailure})
	l.turn = capability.ProfileTurn{Scope: task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"},
		Selection: profileTestSelection{f.provider.binding}, Authority: f.provider, ChatHandle: "chat", Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"}}
	return l
}

func TestSelectComposesTheFacadeInsideSelection(t *testing.T) {
	ctx := context.Background()
	refuse := func(repo.SelectedJournal, clientport.ProfileClient, peerport.Authority) (*Ingress, error) {
		t.Fatal("refused selection composed a facade")
		return nil, nil
	}
	g, err := Select(ctx, false, nil, capability.ProfileTurn{}, refuse)
	delegationTestFailure(t, err, "TASK_RUNTIME_INPUT_INVALID")
	if g != nil {
		t.Fatal(g)
	}
	// A lifetime that was never composed is unavailable, not a refused input.
	if g, err = Select(ctx, true, nil, capability.ProfileTurn{}, refuse); g != nil || err != task.ErrUnavailable {
		t.Fatal(g, err)
	}
	l := profileTestNew(t)
	broken := errors.New("broken")
	g, err = Select(ctx, true, l.Service, l.turn, func(repo.SelectedJournal, clientport.ProfileClient, peerport.Authority) (*Ingress, error) {
		return &Ingress{}, broken
	})
	if g != nil || err != broken {
		t.Fatal("failed composition published a facade", g, err)
	}
	built := delegationTestNew(t, delegationTestSetup(t, task.Codex).selected(t, 1))
	g, err = Select(ctx, true, l.Service, l.turn, func(route repo.SelectedJournal, client clientport.ProfileClient, authority peerport.Authority) (*Ingress, error) {
		if Missing(route) || client != clientport.ProfileClient(l.client) || Missing(authority) || authority == l.turn.Authority {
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

type profileTestStoppable struct{ *runtimeTestObserved }

func (profileTestStoppable) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true}, nil
}

func TestChatCodexOffersNoStop(t *testing.T) {
	stoppable := profileTestStoppable{&runtimeTestObserved{delegationTestProvider: &delegationTestProvider{}}}
	got, err := ChatCodex(stoppable).Supports(context.Background(), task.Binding{})
	if err != nil || got != (task.Capabilities{Create: true, Continue: true, Message: true}) {
		t.Fatal(got, err)
	}
	if !Missing(ChatCodex(nil)) || !Missing(ChatCodex((*runtimeTestObserved)(nil))) {
		t.Fatal("an absent provider was wrapped into a present one")
	}
}

// Only a child that can be named is read for a task.
func TestOwedReadsOnlyTheNamedChild(t *testing.T) {
	root := profile.Root{Path: "/fixture/task", ProfileID: "profile"}
	var asked []profile.Root
	unfinished := func(r profile.Root) bool { asked = append(asked, r); return true }
	child := &profileTestChild{roots: []profile.Root{root, {}}, errs: []error{nil, errors.New("gone")}}
	owed := Owed(child, unfinished)
	if child.reads != 0 {
		t.Fatal("read before it was asked")
	}
	var absent *profileTestChild
	if !owed() || owed() || Owed(absent, unfinished)() || !slices.Equal(asked, []profile.Root{root}) {
		t.Fatal(asked)
	}
}

func TestHandedOffLooksOnlyAtAChildThatCanBeNamed(t *testing.T) {
	root := profile.Root{Path: "/fixture/task", ProfileID: "profile"}
	for serves, unread := range map[bool]string{false: "none", true: "unknown"} {
		var asked []profile.Root
		look := func(r profile.Root) (unfinished, ever, whole bool) { asked = append(asked, r); return true, true, true }
		child := &profileTestChild{roots: []profile.Root{root, {}}, errs: []error{nil, errors.New("gone")}}
		on := !serves
		current := func() bool { return on }
		handedOff := HandedOff(child, look, current)
		on = serves // Known only once the start composed the handoff.
		var absent *profileTestChild
		if first, gone, none := handedOff(), handedOff(), HandedOff(absent, look, current)(); first != "some" || gone != unread || none != unread || !slices.Equal(asked, []profile.Root{root}) {
			t.Fatal(serves, first, gone, none, asked)
		}
	}
}

// A journal that does not show everything holds an update back only where the run
// serves the handoff, or where a task was handed off before.
func TestHandedOffIsUnsureOnlyWhereTheHandoffWasUsed(t *testing.T) {
	for name, tc := range map[string]struct {
		unfinished, ever, whole bool
		off, on                 string
	}{
		"no task, or no journal":      {whole: true, off: "none", on: "none"},
		"all at their end":            {ever: true, whole: true, off: "none", on: "none"},
		"one unfinished":              {unfinished: true, ever: true, whole: true, off: "some", on: "some"},
		"one unfinished, not settled": {unfinished: true, ever: true, off: "some", on: "some"},
		"handed off before":           {ever: true, off: "unknown", on: "unknown"},
		"cannot be read":              {off: "none", on: "unknown"},
	} {
		look := func(profile.Root) (unfinished, ever, whole bool) { return tc.unfinished, tc.ever, tc.whole }
		for serves, want := range map[bool]string{false: tc.off, true: tc.on} {
			child := &profileTestChild{roots: []profile.Root{{}}, errs: []error{nil}}
			if got := HandedOff(child, look, func() bool { return serves })(); got != want {
				t.Error(name, serves, got)
			}
		}
	}
}
