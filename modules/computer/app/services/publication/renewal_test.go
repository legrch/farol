package publication

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/connector"
)

var renewalNow = time.UnixMilli(1_700_000_000_000)

func renewalApproval(expires time.Time) authority.Approval {
	return authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, FilePolicy: authority.RootScopedFiles,
		Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: expires}
}

// renewable is a root with one renewable publication at fence 1 whose
// stored approval expires within the refresh lead time. The owner reads
// return the stored approval, then the renewed one at the next revision.
func renewable(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	if _, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
		t.Fatal(err)
	}
	h.now = renewalNow
	h.identity = port.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	stored := renewalApproval(renewalNow.Add(time.Minute))
	h.svc.known = &Known{Publication: connector.Publication{Fence: "1", PublishOperationID: "publication"}, Approval: stored.Clone(), Renewable: true}
	h.owner = func(read int) (port.ApprovalStatus, *authority.Approval) {
		if read == 1 {
			copy := stored.Clone()
			return port.ApprovalStatus{Revision: 4, Generation: 3, ApprovalPresent: true}, &copy
		}
		renewed := h.renewed[len(h.renewed)-1].Clone()
		return port.ApprovalStatus{Revision: 5, Generation: 3, ApprovalPresent: true}, &renewed
	}
	return h
}

// One owner refresh claims one operation, publishes under the currentness
// check, reads the effect back within its own bound and records it, with
// the projection held for writing throughout.
func TestRefreshRenewsTheOwnersPublication(t *testing.T) {
	h := renewable(t)
	record := h.svc.known
	if _, err := h.svc.Refresh(context.Background(), RefreshCommand{}); err != nil {
		t.Fatal(err)
	}
	want := renewalNow.Add(authority.TaskGrantLifetime)
	if len(h.claimed) != 1 || h.claimed[0] != "refresh-1" || len(h.renewed) != 1 || !h.renewed[0].ExpiresAt.Equal(want) || h.published != 1 {
		t.Fatal("publication", h.claimed, h.renewed, h.published)
	}
	if h.svc.known != record || record.Current == nil || !record.Current.ExpiresAt.Equal(want) || record.RefreshCount != 1 ||
		!record.CurrentApproval().ExpiresAt.Equal(want) || !record.Approval.ExpiresAt.Equal(renewalNow.Add(time.Minute)) || h.svc.unknown {
		t.Fatal("record", record)
	}
	if h.ownerReads != 2 || len(h.ownerHeld) != 2 || !h.ownerHeld[0] || !h.ownerHeld[1] {
		t.Fatal("projection not held for the owner reads", h.ownerHeld)
	}
	if len(h.timers.bounds) != 1 || h.timers.bounds[0] != 5*time.Second || h.timers.stopped != 1 || len(h.participants) != 0 {
		t.Fatal("readback bound", h.timers.bounds, h.timers.stopped, h.participants)
	}
	if !h.projection.TryLock() || mutexHeld(&h.effects) {
		t.Fatal("gate left held")
	}
}

// A refresh refused before its claim changes nothing.
func TestRefreshRefusesBeforeTheClaim(t *testing.T) {
	missing := authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		ctx  context.Context
		edit func(*harness)
		want func(error) bool
	}{
		"cancelled":     {ctx: cancelled, want: unavailable},
		"retiring":      {edit: func(h *harness) { h.svc.retiring = true }, want: unavailable},
		"no record":     {edit: func(h *harness) { h.svc.known = nil }, want: unavailable},
		"unknown":       {edit: func(h *harness) { h.svc.unknown = true }, want: unavailable},
		"exhausted":     {edit: func(h *harness) { h.svc.exhausted = true }, want: unavailable},
		"fence crossed": {edit: func(h *harness) { h.svc.revision = 2 }, want: unavailable},
		"other owner":   {edit: func(h *harness) { h.identity.OwnerID = "other" }, want: unavailable},
		"stored absent": {edit: func(h *harness) {
			h.owner = func(int) (port.ApprovalStatus, *authority.Approval) { return port.ApprovalStatus{}, nil }
		}, want: func(err error) bool {
			var f *authority.Failure
			return errors.As(err, &f) && *f == *missing
		}},
		"generation": {edit: func(h *harness) { h.svc.known.Approval.Generation = 4 }, want: unavailable},
		"store generation": {edit: storedAs(func(status *port.ApprovalStatus, _ *authority.Approval) {
			status.Generation = 4
		}), want: unavailable},
		"unacknowledged expiry": {edit: storedAs(func(_ *port.ApprovalStatus, a *authority.Approval) {
			a.ExpiresAt = a.ExpiresAt.Add(time.Millisecond)
		}), want: unavailable},
		"not renewable": {edit: func(h *harness) { h.svc.known.Renewable = false }, want: func(err error) bool { return err == nil }},
		"fresh":         {edit: func(h *harness) { h.now = renewalNow.Add(-time.Hour) }, want: func(err error) bool { return err == nil }},
		"store":         {edit: func(h *harness) { h.notRenewable = true }, want: unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			if tc.edit != nil {
				tc.edit(h)
			}
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			_, err := h.svc.Refresh(ctx, RefreshCommand{})
			if !tc.want(err) || len(h.claimed) != 0 || len(h.renewed) != 0 || h.svc.unknown != (name == "unknown") ||
				(h.svc.known != nil && (h.svc.known.Current != nil || h.svc.known.RefreshCount != 0)) {
				t.Fatal(err, h.claimed, h.renewed, h.svc.unknown)
			}
		})
	}
}

// storedAs changes what the owner read reports as stored.
func storedAs(change func(*port.ApprovalStatus, *authority.Approval)) func(*harness) {
	return func(h *harness) {
		owner := h.owner
		h.owner = func(read int) (port.ApprovalStatus, *authority.Approval) {
			status, approval := owner(read)
			change(&status, approval)
			return status, approval
		}
	}
}

// A Store refusal after the claim poisons the root unless it is a
// classified known refusal; a failed readback always poisons it.
func TestRefreshClassifiesTheStoreOutcome(t *testing.T) {
	known := authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	for name, tc := range map[string]struct {
		edit   func(*harness)
		want   error
		poison bool
	}{
		"known refusal": {edit: func(h *harness) { h.renewErr = known }, want: known},
		"unknown":       {edit: func(h *harness) { h.renewErr = errUnknownIO }, want: errUnknownIO, poison: true},
		"unclassified":  {edit: func(h *harness) { h.renewErr = errStatus }, want: errStatus, poison: true},
		"readback": {edit: func(h *harness) {
			owner := h.owner
			h.owner = func(read int) (port.ApprovalStatus, *authority.Approval) {
				status, a := owner(read)
				if read == 2 {
					status.Revision = 6
				}
				return status, a
			}
		}, want: errUnavailable, poison: true},
		"replaced record": {edit: func(h *harness) {
			h.afterRenew = func() { h.svc.known = &Known{Publication: h.svc.known.Publication, Approval: h.svc.known.Approval} }
		}, want: errUnavailable, poison: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			tc.edit(h)
			_, err := h.svc.Refresh(context.Background(), RefreshCommand{})
			if !errors.Is(err, tc.want) || h.svc.unknown != tc.poison || len(h.claimed) != 1 {
				t.Fatal(err, h.svc.unknown, h.claimed)
			}
		})
	}
}

// A bounded refresh ends with its own bound, measured by the injected
// timers, and the readback keeps its own.
func TestRefreshBoundEndsTheRefresh(t *testing.T) {
	h := renewable(t)
	if _, err := h.svc.Refresh(context.Background(), RefreshCommand{Bound: 7 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if len(h.timers.bounds) != 2 || h.timers.bounds[0] != 7*time.Second || h.timers.bounds[1] != readbackBound || h.timers.stopped != 2 {
		t.Fatal(h.timers.bounds, h.timers.stopped)
	}
	h = renewable(t)
	owner := h.owner
	h.owner = func(read int) (port.ApprovalStatus, *authority.Approval) {
		if read == 1 {
			h.timers.expire()
			<-h.ownerCtx.Done()
		}
		return owner(read)
	}
	if _, err := h.svc.Refresh(context.Background(), RefreshCommand{Bound: 7 * time.Second}); !errors.Is(err, errUnavailable) || len(h.claimed) != 0 {
		t.Fatal("expired bound still refreshed", err, h.claimed)
	}
}

type slot struct {
	binding *port.TaskBinding
	calls   int
	held    []bool
	h       *harness
}

func (s *slot) WithCurrent(_ context.Context, inspect func(*port.TaskBinding) error) error {
	s.calls++
	// The concrete host guard holds F, then R, across the inspection.
	s.h.fence.Lock()
	defer s.h.fence.Unlock()
	s.h.state.Lock()
	defer s.h.state.Unlock()
	return inspect(s.binding)
}

// A slot renewal is current only while it is the attached renewal of the
// same publication and host identity; the check runs inside the slot
// owner's own currentness and takes no root gate again.
func TestWithRenewalCurrentChecksTheAttachedSlot(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*harness, *Renewal, *slot)
		ok   bool
	}{
		"current":     {ok: true},
		"no binding":  {edit: func(_ *harness, _ *Renewal, s *slot) { s.binding = nil }},
		"unknown":     {edit: func(h *harness, _ *Renewal, _ *slot) { h.svc.unknown = true }},
		"detached":    {edit: func(h *harness, _ *Renewal, _ *slot) { h.svc.renewal = &Renewal{} }},
		"no record":   {edit: func(h *harness, _ *Renewal, _ *slot) { h.svc.known = nil }},
		"republished": {edit: func(h *harness, _ *Renewal, _ *slot) { h.svc.known.Publication.SettingsRevision = "other" }},
		"profile":     {edit: func(_ *harness, r *Renewal, _ *slot) { r.Host.ProfileID = "other" }},
		"backend":     {edit: func(_ *harness, r *Renewal, _ *slot) { r.Host.BackendGeneration = "other" }},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			owner := &slot{binding: &port.TaskBinding{}, h: h}
			renewal := &Renewal{Owner: owner, Publication: h.svc.known.Publication, Host: port.ConnectorHost{ProfileID: "profile", BackendGeneration: "backend", ConnectorGeneration: 2}}
			h.svc.renewal = renewal
			if tc.edit != nil {
				tc.edit(h, renewal, owner)
			}
			called := false
			err := h.svc.withRenewalCurrent(context.Background(), renewal, func() error { called = true; return nil })
			if (err == nil) != tc.ok || called != tc.ok || owner.calls != 1 || (!tc.ok && !errors.Is(err, errUnavailable)) {
				t.Fatal(err, called, owner.calls)
			}
		})
	}
}

// Attached selects the renewal attached when the refresh starts, and the
// owner's own publication when none is.
func TestRefreshAttachedSelectsTheAttachedSlot(t *testing.T) {
	h := renewable(t)
	owner := &slot{h: h}
	h.svc.renewal = &Renewal{Owner: owner, Publication: h.svc.known.Publication}
	if out, err := h.svc.Refresh(context.Background(), RefreshCommand{Attached: true}); out != nil || !errors.Is(err, errUnavailable) || owner.calls != 1 {
		t.Fatal("attached slot not consulted", out, err, owner.calls)
	}
	h.svc.renewal, h.ownerReads = nil, 0
	if _, err := h.svc.Refresh(context.Background(), RefreshCommand{Attached: true}); err != nil || owner.calls != 1 || h.svc.known.RefreshCount != 1 {
		t.Fatal("owner publication not refreshed", err, owner.calls, h.svc.known.RefreshCount)
	}
}

// Attach replaces the attached renewal; Detach clears only the slot's own.
func TestAttachAndDetachKeepOneRenewal(t *testing.T) {
	h := newHarness(t)
	older, newer := &Renewal{}, &Renewal{}
	var olderRecord, newerRecord *Renewal
	attach := func(r *Renewal, record **Renewal) {
		if _, err := h.svc.AttachRenewal(context.Background(), AttachRenewalCommand{Renewal: r, Attached: func() {
			if !mutexHeld(&h.state) {
				t.Fatal("attached outside R")
			}
			*record = r
		}}); err != nil {
			t.Fatal(err)
		}
	}
	detach := func(record *Renewal) {
		if _, err := h.svc.DetachRenewal(context.Background(), DetachRenewalCommand{Attached: func() *Renewal { return record }}); err != nil {
			t.Fatal(err)
		}
	}
	attach(older, &olderRecord)
	if h.svc.renewal != older || olderRecord != older {
		t.Fatal("attach")
	}
	attach(newer, &newerRecord)
	detach(olderRecord)
	if h.svc.renewal != newer {
		t.Fatal("a stale slot detached a newer renewal")
	}
	detach(newerRecord)
	if h.svc.renewal != nil {
		t.Fatal("detach")
	}
	if out, err := h.svc.DetachRenewal(context.Background(), DetachRenewalCommand{}); out != nil || !errors.Is(err, errUnavailable) {
		t.Fatal(out, err)
	}
}

// attached is renewable plus one attached slot renewal whose participant the
// Store still holds under the sealed ceiling.
func attached(t *testing.T) (*harness, *Renewal, *slot) {
	t.Helper()
	h := renewable(t)
	approval := h.svc.known.Approval.Clone()
	participant := authority.Participant{ParticipantID: "participant", Role: authority.Main}
	h.access = port.AccessSnapshot{Participant: &participant, Approval: &approval}
	owner := &slot{binding: &port.TaskBinding{}, h: h}
	renewal := &Renewal{Owner: owner, Publication: h.svc.known.Publication,
		Host: port.ConnectorHost{ProfileID: "profile", BackendGeneration: "backend", ConnectorGeneration: 2},
		Seal: port.ConnectorExecutionCeiling{Participant: participant.Clone(), Approval: approval.Clone()}}
	h.svc.renewal = renewal
	return h, renewal, owner
}

// A slot refresh qualifies its original participant before the claim and
// checks the slot's own currentness at planning, qualification, publication
// and after the commit, never taking the root gates itself.
func TestRefreshRenewsTheAttachedSlot(t *testing.T) {
	h, renewal, owner := attached(t)
	if _, err := h.svc.Refresh(context.Background(), RefreshCommand{Renewal: renewal}); err != nil {
		t.Fatal(err)
	}
	if len(h.participants) != 1 || h.participants[0] != "participant" || owner.calls != 4 || len(h.claimed) != 1 || h.published != 1 ||
		h.svc.known.RefreshCount != 1 || h.svc.unknown {
		t.Fatal(h.participants, owner.calls, h.claimed, h.published, h.svc.known.RefreshCount)
	}
}

// A slot whose participant, consent or attachment no longer matches claims
// and writes nothing.
func TestRefreshRefusesAnUnqualifiedSlot(t *testing.T) {
	for name, edit := range map[string]func(*harness, *Renewal, *slot){
		"no participant": func(h *harness, _ *Renewal, _ *slot) { h.access.Participant = nil },
		"no approval":    func(h *harness, _ *Renewal, _ *slot) { h.access.Approval = nil },
		"participant ceiling": func(h *harness, _ *Renewal, _ *slot) {
			h.access.Participant.Grant.AuthorityID = "other"
		},
		"approval policy": func(h *harness, _ *Renewal, _ *slot) { h.access.Approval.Commands = authority.WorkspaceCommands },
		"detached during qualification": func(h *harness, _ *Renewal, _ *slot) {
			h.onSnapshot = func() { h.svc.renewal = nil }
		},
		"no connector generation": func(_ *harness, r *Renewal, _ *slot) { r.Host.ConnectorGeneration = 0 },
		"not the attached slot":   func(h *harness, _ *Renewal, _ *slot) { h.svc.renewal = &Renewal{} },
	} {
		t.Run(name, func(t *testing.T) {
			h, renewal, owner := attached(t)
			edit(h, renewal, owner)
			out, err := h.svc.Refresh(context.Background(), RefreshCommand{Renewal: renewal})
			if out != nil || err == nil || len(h.claimed) != 0 || len(h.renewed) != 0 || h.svc.unknown || h.svc.known.RefreshCount != 0 {
				t.Fatal(out, err, h.claimed, h.renewed, h.svc.unknown)
			}
		})
	}
}

// A withdrawal, a replaced record, a lost consent or an observation that is no
// longer fresh when the Store asks to publish refuses before the write. The
// Store classifies that refusal, so the root stays known.
func TestRefreshThatCrossesBeforePublicationWritesNothing(t *testing.T) {
	refused := authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	for name, cross := range map[string]func(*harness){
		"withdrawn": func(h *harness) {
			if _, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
				panic(err)
			}
		},
		"replaced record": func(h *harness) { copy := *h.svc.known; h.svc.known = &copy },
		"not renewable":   func(h *harness) { h.svc.known.Renewable = false },
		"stale": func(h *harness) {
			h.now = renewalNow.Add(authority.ApprovalRefreshObservationAge + time.Millisecond)
		},
		"clock moved back": func(h *harness) { h.now = renewalNow.Add(-time.Millisecond) },
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			h.preRefusal = refused
			h.afterClaim = func() { cross(h) }
			out, err := h.svc.Refresh(context.Background(), RefreshCommand{})
			if out != nil || !errors.Is(err, refused) || len(h.claimed) != 1 || h.published != 0 || h.svc.unknown ||
				h.svc.known.Current != nil || h.svc.known.RefreshCount != 0 {
				t.Fatal(out, err, h.claimed, h.published, h.svc.unknown)
			}
		})
	}
}

// The observation's age is checked again before the claim: a slow participant
// qualification spends no operation ID. The limit itself is still fresh.
func TestRefreshExpiresItsObservationBeforeTheClaim(t *testing.T) {
	for name, tc := range map[string]struct {
		age   time.Duration
		claim int
	}{
		"limit":   {authority.ApprovalRefreshObservationAge, 1},
		"expired": {authority.ApprovalRefreshObservationAge + time.Millisecond, 0},
		"back":    {-time.Millisecond, 0},
	} {
		t.Run(name, func(t *testing.T) {
			h, renewal, _ := attached(t)
			h.onSnapshot = func() { h.now = renewalNow.Add(tc.age) }
			_, err := h.svc.Refresh(context.Background(), RefreshCommand{Renewal: renewal})
			if (err == nil) != (tc.claim == 1) || len(h.claimed) != tc.claim || len(h.renewed) != tc.claim || h.svc.unknown {
				t.Fatal(err, h.claimed, h.renewed)
			}
		})
	}
}

// A withdrawal after the acknowledged write keeps the known commit and
// refuses the refresh without making the root unknown.
func TestRefreshThatCrossesAfterTheCommitKeepsItKnown(t *testing.T) {
	h := renewable(t)
	h.afterRenew = func() {
		if _, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := h.svc.Refresh(context.Background(), RefreshCommand{})
	if out != nil || !errors.Is(err, errUnavailable) || h.svc.unknown || h.svc.known.Current == nil || h.svc.known.RefreshCount != 1 {
		t.Fatal(out, err, h.svc.unknown, h.svc.known.RefreshCount)
	}
}

// The readback must show exactly the acknowledged effect on the same record;
// anything else leaves the root unknown and records no renewal.
func TestRefreshPoisonsOnAnUnconfirmedReadback(t *testing.T) {
	type read struct {
		status   port.ApprovalStatus
		approval *authority.Approval
	}
	for name, edit := range map[string]func(*harness, *read){
		"absent":     func(_ *harness, r *read) { r.status.ApprovalPresent = false },
		"no value":   func(_ *harness, r *read) { r.approval = nil },
		"revision":   func(_ *harness, r *read) { r.status.Revision = 4 },
		"generation": func(_ *harness, r *read) { r.status.Generation = 4 },
		"policy":     func(_ *harness, r *read) { r.approval.Commands = authority.WorkspaceCommands },
		"expiry":     func(_ *harness, r *read) { r.approval.ExpiresAt = r.approval.ExpiresAt.Add(time.Millisecond) },
		"count":      func(h *harness, _ *read) { h.svc.known.RefreshCount = ^uint64(0) },
		"ended": func(h *harness, _ *read) {
			h.onOwner = func(ctx context.Context) {
				if h.ownerReads == 2 {
					h.timers.expire()
					<-ctx.Done()
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			owner := h.owner
			h.owner = func(n int) (port.ApprovalStatus, *authority.Approval) {
				status, approval := owner(n)
				r := read{status, approval}
				if n == 2 {
					edit(h, &r)
				}
				return r.status, r.approval
			}
			count := h.svc.known.RefreshCount
			_, err := h.svc.Refresh(context.Background(), RefreshCommand{})
			if !errors.Is(err, errUnavailable) || !h.svc.unknown || h.svc.known.Current != nil ||
				(name != "count" && h.svc.known.RefreshCount != count) {
				t.Fatal(err, h.svc.unknown, h.svc.known.Current, h.svc.known.RefreshCount)
			}
		})
	}
}

// The readback outlives the caller: an ended refresh context after the
// acknowledged write still records it, and only then refuses the caller.
func TestRefreshReadsBackAfterItsCallerEnds(t *testing.T) {
	h := renewable(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.afterRenew = cancel
	if _, err := h.svc.Refresh(ctx, RefreshCommand{}); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if h.svc.known.RefreshCount != 1 || h.svc.unknown {
		t.Fatal(h.svc.known.RefreshCount, h.svc.unknown)
	}
}

// A bounded refresh leaves no goroutine or timer behind, whether it renews,
// refuses or fails: both watchers are joined before Refresh returns. The
// bubble fails the test when a goroutine outlives it.
func TestRefreshJoinsItsWatchers(t *testing.T) {
	for name, tc := range map[string]struct {
		edit   func(*harness)
		timers int
	}{
		"renews":  {timers: 2},
		"refuses": {edit: func(h *harness) { h.svc.retiring = true }, timers: 1},
		"poisons": {edit: func(h *harness) { h.renewErr = errStatus }, timers: 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := renewable(t)
				if tc.edit != nil {
					tc.edit(h)
				}
				_, _ = h.svc.Refresh(context.Background(), RefreshCommand{Bound: 5 * time.Second})
				if len(h.timers.bounds) != tc.timers || h.timers.stopped != tc.timers {
					t.Fatal(h.timers.bounds, h.timers.stopped)
				}
			})
		})
	}
}

// The owner's own currentness holds F, then R, across the inspection.
func TestWithRenewalCurrentHoldsTheRootGatesForTheOwner(t *testing.T) {
	h := renewable(t)
	fence, state := false, false
	if err := FixtureOf(h.svc).WithRenewalCurrent(context.Background(), nil, func() error {
		fence, state = mutexHeld(&h.fence), mutexHeld(&h.state)
		return nil
	}); err != nil || !fence || !state {
		t.Fatal(err, fence, state)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("gate left held")
	}
}

// The readback records the renewal only under F and R, so a withdrawal or a
// record reader in progress holds the record still.
func TestRefreshRecordsTheRenewalUnderTheRootGates(t *testing.T) {
	for name, gate := range map[string]func(*harness) *sync.Mutex{
		"fence": func(h *harness) *sync.Mutex { return &h.fence },
		"state": func(h *harness) *sync.Mutex { return &h.state },
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			reading, proceed := make(chan struct{}), make(chan struct{})
			h.onOwner = func(context.Context) {
				if h.ownerReads == 2 {
					close(reading)
					<-proceed
				}
			}
			done := make(chan error, 1)
			go func() {
				_, err := h.svc.Refresh(context.Background(), RefreshCommand{})
				done <- err
			}()
			<-reading
			held := gate(h)
			held.Lock()
			close(proceed)
			select {
			case err := <-done:
				held.Unlock()
				t.Fatal("refresh crossed a held gate", err)
			case <-time.After(20 * time.Millisecond):
			}
			count := h.svc.known.RefreshCount
			held.Unlock()
			if err := <-done; err != nil || count != 0 || h.svc.known.RefreshCount != 1 {
				t.Fatal(err, count, h.svc.known.RefreshCount)
			}
		})
	}
}

// A refresh refused before its claim is typed as one, keeping its cause; after
// the claim or over an unknown effect it is not, and on an unknown root it is
// Uncertain, whatever its cause is classified as.
func TestRefreshTypesOnlyARefusalThatClaimedNothing(t *testing.T) {
	taken := errors.New("claim taken")
	unconfirmed := authority.Fail("COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN", "connector-owner")
	classified := authority.Fail("WORKSPACE_REQUEST_CANCELLED", "authority-store")
	dead, cancel := context.WithCancel(context.Background())
	cancel()
	withdraw := func(h *harness) {
		if _, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
			panic(err)
		}
	}
	for name, tc := range map[string]struct {
		edit    func(*harness)
		ctx     context.Context
		cause   error
		typed   bool
		claimed int
		unknown bool
	}{
		"ended context":     {ctx: dead, cause: errUnavailable, typed: true},
		"retiring":          {edit: func(h *harness) { h.svc.retiring = true }, cause: errUnavailable, typed: true},
		"withdrawn":         {edit: withdraw, cause: errUnavailable, typed: true},
		"not renewable":     {edit: func(h *harness) { h.notRenewable = true }, cause: errUnavailable, typed: true},
		"claim refused":     {edit: func(h *harness) { h.refuse = taken }, cause: taken, typed: true},
		"unknown root":      {edit: func(h *harness) { h.svc.unknown = true }, cause: errUnavailable, unknown: true},
		"unknown and ended": {edit: func(h *harness) { h.svc.unknown = true }, ctx: dead, cause: errUnavailable, unknown: true},
		"unknown, classified store": {edit: func(h *harness) {
			h.svc.unknown = true
			h.ownerErr = func(int) error { return classified }
		}, cause: classified, unknown: true},
		"classified readback": {edit: func(h *harness) {
			h.ownerErr = func(read int) error {
				if read == 2 {
					return classified
				}
				return nil
			}
		}, cause: classified, claimed: 1, unknown: true},
		"unknown effect":   {edit: func(h *harness) { h.refuse = unconfirmed }, cause: unconfirmed},
		"crossed at write": {edit: func(h *harness) { h.afterClaim = func() { withdraw(h) } }, cause: errUnavailable, claimed: 1, unknown: true},
		"failed write":     {edit: func(h *harness) { h.renewErr = errStatus }, cause: errStatus, claimed: 1, unknown: true},
		"crossed after":    {edit: func(h *harness) { h.afterRenew = func() { withdraw(h) } }, cause: errUnavailable, claimed: 1},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			if tc.edit != nil {
				tc.edit(h)
			}
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			out, err := h.svc.Refresh(ctx, RefreshCommand{})
			var refusal *Refusal
			var uncertain *Uncertain
			if out != nil || !errors.Is(err, tc.cause) || errors.As(err, &refusal) != tc.typed || len(h.claimed) != tc.claimed ||
				errors.As(err, &uncertain) != tc.unknown || h.svc.unknown != tc.unknown {
				t.Fatal(out, err, h.claimed)
			}
			if tc.typed && (refusal.Error() != tc.cause.Error() || refusal.Unwrap() != tc.cause) {
				t.Fatal("cause changed", refusal.Error())
			}
			if tc.unknown && (uncertain.Error() != tc.cause.Error() || uncertain.Unwrap() != tc.cause) {
				t.Fatal("cause changed", uncertain.Error())
			}
		})
	}
}
