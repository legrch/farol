package publication

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/pkg/clock"
)

// The publication service is real. Of its Store only the status after a
// withdrawal is read, and no check here lets a bound run out.
type unused struct {
	repo.PublicationStore
	client.PublicationCodec
}

func (unused) Status(context.Context) (repo.ApprovalStatus, error) { return repo.ApprovalStatus{}, nil }

func root(t *testing.T, identity func() authority.PublicationIdentity) *app.Service {
	t.Helper()
	return rooted(t, &sync.Mutex{}, identity)
}

func rooted(t *testing.T, effects app.Gate, identity func() authority.PublicationIdentity) *app.Service {
	t.Helper()
	refused := errors.New("root unavailable")
	service, err := app.New(app.Dependencies{Effects: effects, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Claims: func(app.Gate, func() bool) (app.Claims, error) {
			return app.ClaimFunc(func(string) error { return nil }), nil
		},
		Store: unused{}, Codec: unused{}, Timers: clock.System{}, Identity: identity,
		Clock: func() port.Clock { return clock.System{} }, NewID: func() (string, error) { return "", refused },
		Unavailable: func() error { return refused }, PublicationUnknown: func() error { return refused }})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func published(t *testing.T) (*app.Service, *Contract) {
	t.Helper()
	service := root(t, func() authority.PublicationIdentity { return authority.PublicationIdentity{} })
	fixture := app.FixtureOf(service)
	fixture.SetRevision(3)
	fixture.SetActive(true)
	fixture.SetKnown(&app.Known{Publication: wire.Publication{Fence: "3"}, Task: "carried"})
	return service, New(service)
}

func current(t *testing.T, c *Contract) Current {
	t.Helper()
	var seen Current
	if err := c.WithCurrent(context.Background(), func(held Current) error { seen = held; return nil }); err != nil {
		t.Fatal(err)
	}
	return seen
}

func TestCurrentProjectsEveryFactOfTheRoot(t *testing.T) {
	service, c := published(t)
	if got := current(t, c); got != (Current{Active: true, Published: true, Fence: "3", Revision: 3, Carried: "carried"}) {
		t.Fatalf("published %+v", got)
	}
	app.FixtureOf(service).SetExhausted(true)
	app.FixtureOf(service).SetUnknown(true)
	app.FixtureOf(service).SetActive(false)
	app.FixtureOf(service).SetKnown(nil)
	if got := current(t, c); got != (Current{Unknown: true, Exhausted: true, Revision: 3}) {
		t.Fatalf("absent %+v", got)
	}
}

func TestIdentityCarriesTheBackendContextAndOwner(t *testing.T) {
	identity := authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	c := New(root(t, func() authority.PublicationIdentity { return identity }))
	want := Identity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner"}
	if got, ok := c.Identity(context.Background()); !ok || got != want {
		t.Fatal(got, ok)
	}
	identity.BackendGeneration = "restarted"
	if got, ok := c.Identity(context.Background()); !ok || got.BackendGeneration != "restarted" {
		t.Fatal("identity was kept instead of read", got, ok)
	}
}

func TestWithdrawalWaitsForTheInspectionAndTheNextCheckSeesIt(t *testing.T) {
	service, c := published(t)
	before := current(t, c)
	entered, release, inspected, withdrawn := make(chan struct{}), make(chan struct{}), make(chan error, 1), make(chan uint64, 1)
	go func() {
		inspected <- c.WithCurrent(context.Background(), func(Current) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	go func() {
		out, err := service.Withdraw(context.Background(), app.WithdrawCommand{})
		if err != nil {
			t.Error(err)
			withdrawn <- 0
			return
		}
		withdrawn <- out.Fence
	}()
	select {
	case <-withdrawn:
		t.Fatal("withdrawal crossed an inspection in progress")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-inspected; err != nil {
		t.Fatal(err)
	}
	if fence := <-withdrawn; fence != before.Revision+1 {
		t.Fatal("withdrawal", fence)
	}
	if after := current(t, c); after.Active || after.Revision != before.Revision+1 || after.Fence != before.Fence {
		t.Fatalf("the next check did not see the withdrawal: %+v", after)
	}
}

// broken is an owner that does not keep the one-callback promise.
type broken struct {
	calls  int
	ignore bool
	failed error
}

func (o broken) WithCurrent(_ context.Context, q app.WithCurrentQuery) (*app.WithCurrentResult, error) {
	for range o.calls {
		if err := q.Inspect(app.Current{}); err != nil && !o.ignore {
			return nil, err
		}
	}
	return &app.WithCurrentResult{}, o.failed
}

func (o broken) Identity(context.Context, app.IdentityQuery) (*app.IdentityResult, error) {
	return nil, o.failed
}

func TestOnlyOneAcceptedInspectionSucceeds(t *testing.T) {
	ctx := context.Background()
	for _, calls := range []int{0, 2} {
		for _, ignore := range []bool{false, true} {
			seen := 0
			err := New(broken{calls: calls, ignore: ignore}).WithCurrent(ctx, func(Current) error { seen++; return nil })
			if err != ErrUnavailable || seen > 1 {
				t.Fatal(calls, ignore, seen, err)
			}
		}
	}
	refused := errors.New("consumer refused")
	for name, owner := range map[string]broken{"kept": {calls: 1}, "swallowed": {calls: 1, ignore: true}} {
		if err := New(owner).WithCurrent(ctx, func(Current) error { return refused }); err != refused {
			t.Fatal(name, err)
		}
	}
	failed := errors.New("private owner diagnostics")
	if err := New(broken{calls: 1, ignore: true, failed: failed}).WithCurrent(ctx, func(Current) error { return nil }); err != ErrUnavailable {
		t.Fatal("owner failure", err)
	}
	if got, ok := New(broken{failed: failed}).Identity(ctx); ok || got != (Identity{}) {
		t.Fatal("failed identity was served", got)
	}
}

func TestAbsentOwnerAndInspectionAreRefused(t *testing.T) {
	ctx := context.Background()
	var typed *app.Service
	var missing *Contract
	for name, c := range map[string]*Contract{"nil": New(nil), "typed nil": New(typed), "no contract": missing} {
		if err := c.WithCurrent(ctx, func(Current) error { t.Fatal(name, "inspected"); return nil }); err != ErrUnavailable {
			t.Fatal(name, err)
		}
		if got, ok := c.Identity(ctx); ok || got != (Identity{}) {
			t.Fatal(name, got)
		}
	}
	_, c := published(t)
	if err := c.WithCurrent(ctx, nil); err != ErrUnavailable {
		t.Fatal(err)
	}
}

// Like the owner's own check, an inspection holds only gates and does not
// depend on the caller's context; the consumer refuses an ended one itself.
func TestAnEndedContextReachesTheOwner(t *testing.T) {
	_, c := published(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	seen := 0
	if err := c.WithCurrent(ctx, func(Current) error { seen++; return nil }); err != nil || seen != 1 {
		t.Fatal(seen, err)
	}
}

// The settings document's withdrawal waits for an admission under way. Meanwhile
// the fence is the published one, and the bar alone says that nothing is current.
func TestAWithdrawalThatWaitsIsTold(t *testing.T) {
	effects := &sync.Mutex{}
	service := rooted(t, effects, func() authority.PublicationIdentity { return authority.PublicationIdentity{} })
	fixture := app.FixtureOf(service)
	fixture.SetRevision(3)
	fixture.SetKnown(&app.Known{Publication: wire.Publication{Fence: "3"}, Task: "carried"})
	c := New(service)
	if current(t, c).Withdrawing {
		t.Fatal("no withdrawal was asked")
	}
	effects.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := service.DeactivateAfterAdmission(context.Background(), app.DeactivateAfterAdmissionCommand{OperationID: "document-change"}); err != nil {
			t.Error(err)
		}
	}()
	for deadline := time.Now().Add(5 * time.Second); !current(t, c).Withdrawing; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the withdrawal is not told")
		}
	}
	if held := current(t, c); held.Fence != "3" || held.Revision != 3 {
		t.Fatalf("%+v", held)
	}
	effects.Unlock()
	<-done
}

func TestCarriedReadsTheHeldSelection(t *testing.T) {
	service, _ := published(t)
	if got := Carried(service); got != "carried" {
		t.Fatal(got)
	}
	app.FixtureOf(service).SetKnown(nil)
	if got := Carried(service); got != nil {
		t.Fatal(got)
	}
}

type failedRead struct{}

func (failedRead) Held(context.Context, app.HeldQuery) (*app.HeldResult, error) {
	return &app.HeldResult{Known: &app.Known{Task: "stale"}}, ErrUnavailable
}

func TestCarriedDropsTheAnswerOfAFailedRead(t *testing.T) {
	if got := Carried(failedRead{}); got != nil {
		t.Fatal(got)
	}
}
