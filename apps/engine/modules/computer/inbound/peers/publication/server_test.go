package publication

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// The publication service is real. Its Store acknowledges the one publication
// these tests make.
type unused struct {
	repoport.Publications
	clientport.PublicationCodec
}

type acknowledging struct {
	unused
}

func (acknowledging) UpdateApproval(context.Context, repoport.ApprovalParams) error { return nil }

func (acknowledging) Status(context.Context) (repoport.ApprovalStatus, error) {
	return repoport.ApprovalStatus{
		Revision:        1,
		ApprovalPresent: true,
	}, nil
}

func (acknowledging) ApprovalDigest(authority.Approval) (string, error) { return "digest", nil }

func root(t *testing.T, identity func() authority.PublicationIdentity) *publicationcap.Capability {
	t.Helper()
	return rooted(t, &sync.Mutex{}, identity)
}

func rooted(t *testing.T, effects publicationcap.Gate, identity func() authority.PublicationIdentity) *publicationcap.Capability {
	t.Helper()
	refused := errors.New("root unavailable")
	service, err := publicationcap.New(publicationcap.Deps{
		Effects:    effects,
		Projection: &sync.RWMutex{},
		Fence:      &sync.Mutex{},
		State:      &sync.Mutex{},
		Claims: func(publicationcap.Gate, func() bool) (func(string) error, error) {
			return func(string) error { return nil }, nil
		},
		Store:              acknowledging{},
		Codec:              acknowledging{},
		Timers:             systemclock.System{},
		Identity:           identity,
		Clock:              func() clock.Clock { return systemclock.System{} },
		NewID:              func() (string, error) { return "", refused },
		Unavailable:        func() error { return refused },
		PublicationUnknown: func() error { return refused },
		Native:             func() bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// publish installs one publication at fence 3, not yet activated.
func publish(t *testing.T, service *publicationcap.Capability) {
	t.Helper()
	ctx := context.Background()
	for range 3 {
		if _, err := service.Withdraw(); err != nil {
			t.Fatal(err)
		}
	}
	prepare := func(context.Context) (*publication.Prepared, error) {
		return &publication.Prepared{
			Task:             "carried",
			Fence:            "3",
			ExpectedRevision: "0",
		}, nil
	}
	if _, err := service.Publish(ctx, capabilityport.DocumentPublishParams{
		Operation: "publication",
		Prepare:   prepare,
	}); err != nil {
		t.Fatal(err)
	}
}

// published is a root that carries one active publication at fence 3.
func published(t *testing.T) (*publicationcap.Capability, *Server) {
	t.Helper()
	service := root(t, func() authority.PublicationIdentity { return authority.PublicationIdentity{} })
	publish(t, service)
	if err := service.Commit(capabilityport.CommitParams{
		Fence:    3,
		Activate: true,
		Install:  nil,
	}); err != nil {
		t.Fatal(err)
	}
	return service, New(service)
}

func current(t *testing.T, c *Server) Current {
	t.Helper()
	var seen Current
	if err := c.WithCurrent(context.Background(), func(held Current) error { seen = held; return nil }); err != nil {
		t.Fatal(err)
	}
	return seen
}

func TestCurrentProjectsEveryFactOfTheRoot(t *testing.T) {
	_, c := published(t)
	if got := current(t, c); got != (Current{
		Active:    true,
		Published: true,
		Fence:     "3",
		Revision:  3,
		Carried:   "carried",
	}) {
		t.Fatalf("published %+v", got)
	}
	absent := New(broken{
		calls: 1,
		held: publication.Current{
			Unknown:   true,
			Exhausted: true,
			Revision:  3,
		},
	})
	if got := current(t, absent); got != (Current{
		Unknown:   true,
		Exhausted: true,
		Revision:  3,
	}) {
		t.Fatalf("absent %+v", got)
	}
}

func TestIdentityCarriesTheBackendContextAndOwner(t *testing.T) {
	identity := authority.PublicationIdentity{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		ComputerID:        "computer",
	}
	c := New(root(t, func() authority.PublicationIdentity { return identity }))
	want := Identity{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
	}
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
		fence, err := service.Withdraw()
		if err != nil {
			t.Error(err)
			withdrawn <- 0
			return
		}
		withdrawn <- fence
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
	held   publication.Current
	ignore bool
	failed error
}

func (o broken) WithCurrent(_ context.Context, inspect func(publication.Current) error) error {
	for range o.calls {
		if err := inspect(o.held); err != nil && !o.ignore {
			return err
		}
	}
	return o.failed
}

func (o broken) Identity() authority.PublicationIdentity { return authority.PublicationIdentity{} }

func TestOnlyOneAcceptedInspectionSucceeds(t *testing.T) {
	ctx := context.Background()
	for _, calls := range []int{0, 2} {
		for _, ignore := range []bool{false, true} {
			seen := 0
			err := New(broken{
				calls:  calls,
				ignore: ignore,
			}).WithCurrent(ctx, func(Current) error { seen++; return nil })
			if err != ErrUnavailable || seen > 1 {
				t.Fatal(calls, ignore, seen, err)
			}
		}
	}
	refused := errors.New("consumer refused")
	for name, owner := range map[string]broken{
		"kept":      {calls: 1},
		"swallowed": {calls: 1, ignore: true},
	} {
		if err := New(owner).WithCurrent(ctx, func(Current) error { return refused }); err != refused {
			t.Fatal(name, err)
		}
	}
	failed := errors.New("private owner diagnostics")
	if err := New(broken{
		calls:  1,
		ignore: true,
		failed: failed,
	}).WithCurrent(ctx, func(Current) error { return nil }); err != ErrUnavailable {
		t.Fatal("owner failure", err)
	}
	if got, ok := New(broken{failed: failed}).Identity(ctx); ok || got != (Identity{}) {
		t.Fatal("failed identity was served", got)
	}
}

func TestAbsentOwnerAndInspectionAreRefused(t *testing.T) {
	ctx := context.Background()
	var typed *publicationcap.Capability
	var missing *Server
	for name, c := range map[string]*Server{
		"nil":         New(nil),
		"typed nil":   New(typed),
		"no contract": missing,
	} {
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
	c := New(service)
	if current(t, c).Withdrawing {
		t.Fatal("no withdrawal was asked")
	}
	effects.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := service.DeactivateAfterAdmission(context.Background(), "document-change"); err != nil {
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

// renewed is the Store of one owner approval that takes its renewal.
type renewed struct {
	acknowledging
	approval authority.Approval
	revision uint64
}

func (r *renewed) UpdateApproval(_ context.Context, p repoport.ApprovalParams) error {
	r.approval, r.revision = p.Approval, r.revision+1
	return nil
}

func (r *renewed) Status(context.Context) (repoport.ApprovalStatus, error) {
	return repoport.ApprovalStatus{
		Revision:        r.revision,
		Generation:      r.approval.Generation,
		ApprovalPresent: true,
	}, nil
}

func (r *renewed) WithOwnerApproval(_ context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	approval := r.approval.Clone()
	return inspect(repoport.ApprovalStatus{
		Revision:        r.revision,
		Generation:      approval.Generation,
		ApprovalPresent: true,
	}, &approval)
}

func (r *renewed) UpdateApprovalWithPublication(_ context.Context, params repoport.UpdateApprovalWithPublicationParams) error {
	p := params.Approval
	publish := params.Publish

	return publish(func() error {
		r.approval, r.revision = p.Approval, r.revision+1
		return nil
	})
}

// The expiry is that of the latest acknowledged approval, read with the rest of
// the publication: the published one, then the renewed one.
func TestCurrentTellsWhenTheLiveApprovalEnds(t *testing.T) {
	approval := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
		FilePolicy: authority.RootScopedFiles,
		Network:    authority.NoNetwork,
		Commands:   authority.NoCommands,
		ExpiresAt:  time.Now().Truncate(time.Millisecond).Add(time.Minute),
	}
	store := &renewed{}
	refused := errors.New("root unavailable")
	service, err := publicationcap.New(publicationcap.Deps{
		Effects:    &sync.Mutex{},
		Projection: &sync.RWMutex{},
		Fence:      &sync.Mutex{},
		State:      &sync.Mutex{},
		Claims: func(publicationcap.Gate, func() bool) (func(string) error, error) {
			return func(string) error { return nil }, nil
		},
		Store:  store,
		Codec:  store,
		Timers: systemclock.System{},
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{
				ProfileID:         "profile",
				BackendGeneration: "backend",
				OwnerID:           "owner",
				ComputerID:        "computer",
			}
		},
		Clock:              func() clock.Clock { return systemclock.System{} },
		NewID:              func() (string, error) { return "refresh", nil },
		Unavailable:        func() error { return refused },
		PublicationUnknown: func() error { return refused },
		Native:             func() bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := New(service)
	prepare := func(context.Context) (*publication.Prepared, error) {
		return &publication.Prepared{
			Approval:         approval,
			Fence:            "1",
			ExpectedRevision: "0",
			Renewable:        true,
		}, nil
	}
	if _, err := service.Withdraw(); err != nil {
		t.Fatal(err)
	}
	if got := current(t, c).ExpiresAt; !got.IsZero() {
		t.Fatal("without a publication", got)
	}
	if _, err := service.Publish(ctx, capabilityport.DocumentPublishParams{
		Operation: "publication",
		Prepare:   prepare,
	}); err != nil {
		t.Fatal(err)
	}
	if got := current(t, c).ExpiresAt; !got.Equal(approval.ExpiresAt) {
		t.Fatal("published", got)
	}
	if err := service.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := current(t, c).ExpiresAt; !got.Equal(store.approval.ExpiresAt) || !got.After(approval.ExpiresAt) {
		t.Fatal("renewed", got, store.approval.ExpiresAt)
	}
}
