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
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/pkg/clock"
)

// The publication service is real. Its Store acknowledges the one publication
// these tests make.
type unused struct {
	repo.PublicationStore
	client.PublicationCodec
}

type acknowledging struct{ unused }

func (acknowledging) UpdateApproval(context.Context, uint64, authority.Approval) error { return nil }

func (acknowledging) Status(context.Context) (repo.ApprovalStatus, error) {
	return repo.ApprovalStatus{Revision: 1, ApprovalPresent: true}, nil
}

func (acknowledging) ApprovalDigest(authority.Approval) (string, error) { return "digest", nil }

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
		Store: acknowledging{}, Codec: acknowledging{}, Timers: clock.System{}, Identity: identity,
		Clock: func() port.Clock { return clock.System{} }, NewID: func() (string, error) { return "", refused },
		Unavailable: func() error { return refused }, PublicationUnknown: func() error { return refused }})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// publish installs one publication at fence 3, not yet activated.
func publish(t *testing.T, service *app.Service) {
	t.Helper()
	ctx := context.Background()
	for range 3 {
		if _, err := service.Withdraw(ctx, app.WithdrawCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	publisher := app.Publisher{Root: service, Prepare: func(context.Context) (*rules.Prepared, error) {
		return &rules.Prepared{Task: "carried", Fence: "3", ExpectedRevision: "0"}, nil
	}}
	if _, err := publisher.Publish(ctx, app.PublishCommand{OperationID: "publication"}); err != nil {
		t.Fatal(err)
	}
}

// published is a root that carries one active publication at fence 3.
func published(t *testing.T) (*app.Service, *Contract) {
	t.Helper()
	service := root(t, func() authority.PublicationIdentity { return authority.PublicationIdentity{} })
	publish(t, service)
	if err := app.Borrow(service).Commit(3, true, nil); err != nil {
		t.Fatal(err)
	}
	return service, New(app.Borrow(service))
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
	_, c := published(t)
	if got := current(t, c); got != (Current{Active: true, Published: true, Fence: "3", Revision: 3, Carried: "carried"}) {
		t.Fatalf("published %+v", got)
	}
	absent := New(broken{calls: 1, held: rules.Current{Unknown: true, Exhausted: true, Revision: 3}})
	if got := current(t, absent); got != (Current{Unknown: true, Exhausted: true, Revision: 3}) {
		t.Fatalf("absent %+v", got)
	}
}

func TestIdentityCarriesTheBackendContextAndOwner(t *testing.T) {
	identity := authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	c := New(app.Borrow(root(t, func() authority.PublicationIdentity { return identity })))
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
	held   rules.Current
	ignore bool
	failed error
}

func (o broken) WithCurrent(_ context.Context, inspect func(rules.Current) error) error {
	for range o.calls {
		if err := inspect(o.held); err != nil && !o.ignore {
			return err
		}
	}
	return o.failed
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
	for name, c := range map[string]*Contract{"nil": New(nil), "typed nil": New(app.Borrow(typed)), "no contract": missing} {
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
	publish(t, service)
	c := New(app.Borrow(service))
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
	if got := Carried(root(t, func() authority.PublicationIdentity { return authority.PublicationIdentity{} })); got != nil {
		t.Fatal(got)
	}
}

type failedRead struct{}

func (failedRead) Held(context.Context, app.HeldQuery) (*app.HeldResult, error) {
	return &app.HeldResult{Known: &rules.Known{Task: "stale"}}, ErrUnavailable
}

func TestCarriedDropsTheAnswerOfAFailedRead(t *testing.T) {
	if got := Carried(failedRead{}); got != nil {
		t.Fatal(got)
	}
}

// renewed is the Store of one owner approval that takes its renewal.
type renewed struct {
	acknowledging
	approval authority.Approval
	revision uint64
}

func (r *renewed) UpdateApproval(_ context.Context, _ uint64, approval authority.Approval) error {
	r.approval, r.revision = approval, r.revision+1
	return nil
}

func (r *renewed) Status(context.Context) (repo.ApprovalStatus, error) {
	return repo.ApprovalStatus{Revision: r.revision, Generation: r.approval.Generation, ApprovalPresent: true}, nil
}

func (r *renewed) WithOwnerApproval(_ context.Context, inspect func(repo.ApprovalStatus, *authority.Approval) error) error {
	approval := r.approval.Clone()
	return inspect(repo.ApprovalStatus{Revision: r.revision, Generation: approval.Generation, ApprovalPresent: true}, &approval)
}

func (r *renewed) UpdateApprovalWithPublication(_ context.Context, _ uint64, approval authority.Approval, publish func(func() error) error) error {
	return publish(func() error {
		r.approval, r.revision = approval, r.revision+1
		return nil
	})
}

// The expiry is that of the latest acknowledged approval, read with the rest of
// the publication: the published one, then the renewed one.
func TestCurrentTellsWhenTheLiveApprovalEnds(t *testing.T) {
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, FilePolicy: authority.RootScopedFiles,
		Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: time.Now().Truncate(time.Millisecond).Add(time.Minute)}
	store := &renewed{}
	refused := errors.New("root unavailable")
	service, err := app.New(app.Dependencies{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Claims: func(app.Gate, func() bool) (app.Claims, error) {
			return app.ClaimFunc(func(string) error { return nil }), nil
		},
		Store: store, Codec: store, Timers: clock.System{},
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
		},
		Clock: func() port.Clock { return clock.System{} }, NewID: func() (string, error) { return "refresh", nil },
		Unavailable: func() error { return refused }, PublicationUnknown: func() error { return refused }})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := New(app.Borrow(service))
	publisher := app.Publisher{Root: service, Prepare: func(context.Context) (*rules.Prepared, error) {
		return &rules.Prepared{Approval: approval, Fence: "1", ExpectedRevision: "0", Renewable: true}, nil
	}}
	if _, err := service.Withdraw(ctx, app.WithdrawCommand{}); err != nil {
		t.Fatal(err)
	}
	if got := current(t, c).ExpiresAt; !got.IsZero() {
		t.Fatal("without a publication", got)
	}
	if _, err := publisher.Publish(ctx, app.PublishCommand{OperationID: "publication"}); err != nil {
		t.Fatal(err)
	}
	if got := current(t, c).ExpiresAt; !got.Equal(approval.ExpiresAt) {
		t.Fatal("published", got)
	}
	if _, err := service.Refresh(ctx, app.RefreshCommand{}); err != nil {
		t.Fatal(err)
	}
	if got := current(t, c).ExpiresAt; !got.Equal(store.approval.ExpiresAt) || !got.After(approval.ExpiresAt) {
		t.Fatal("renewed", got, store.approval.ExpiresAt)
	}
}
