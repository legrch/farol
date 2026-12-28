package delegation

// The profile service is real; its journal owners and client are CPU doubles.
// Nothing here opens storage or connects a provider.
import (
	"context"
	"errors"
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
)

type profileTestSelection struct{ binding task.Binding }

func (s profileTestSelection) Binding() task.Binding { return s.binding }
func (profileTestSelection) Follows() bool           { return false }

type profileTestClient struct {
	clientport.ProfileClient
	closes int
}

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
		Missing: Missing, Refuse: profilesvc.Refuse, Classify: profilesvc.RuntimeFailure})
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
	delegationTestComposed(t, err, "TASK_RUNTIME_INPUT_INVALID")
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
