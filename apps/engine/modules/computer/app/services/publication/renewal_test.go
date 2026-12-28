package publication

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
	h.identity = authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	stored := renewalApproval(renewalNow.Add(time.Minute))
	h.svc.known = &Known{Publication: connector.Publication{Fence: "1", PublishOperationID: "publication"}, Approval: stored.Clone(), Renewable: true}
	h.owner = func(read int) (repo.ApprovalStatus, *authority.Approval) {
		if read == 1 {
			copy := stored.Clone()
			return repo.ApprovalStatus{Revision: 4, Generation: 3, ApprovalPresent: true}, &copy
		}
		renewed := h.renewed[len(h.renewed)-1].Clone()
		return repo.ApprovalStatus{Revision: 5, Generation: 3, ApprovalPresent: true}, &renewed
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
			h.owner = func(int) (repo.ApprovalStatus, *authority.Approval) { return repo.ApprovalStatus{}, nil }
		}, want: func(err error) bool {
			var f *authority.Failure
			return errors.As(err, &f) && *f == *missing
		}},
		"generation": {edit: func(h *harness) { h.svc.known.Approval.Generation = 4 }, want: unavailable},
		"store generation": {edit: storedAs(func(status *repo.ApprovalStatus, _ *authority.Approval) {
			status.Generation = 4
		}), want: unavailable},
		"unacknowledged expiry": {edit: storedAs(func(_ *repo.ApprovalStatus, a *authority.Approval) {
			a.ExpiresAt = a.ExpiresAt.Add(time.Millisecond)
		}), want: unavailable},
		"not renewable": {edit: func(h *harness) { h.svc.known.Renewable = false }, want: func(err error) bool { return err == nil }},
		"fresh":         {edit: func(h *harness) { h.now = renewalNow.Add(-time.Hour) }, want: func(err error) bool { return err == nil }},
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
func storedAs(change func(*repo.ApprovalStatus, *authority.Approval)) func(*harness) {
	return func(h *harness) {
		owner := h.owner
		h.owner = func(read int) (repo.ApprovalStatus, *authority.Approval) {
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
			h.owner = func(read int) (repo.ApprovalStatus, *authority.Approval) {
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
	h.owner = func(read int) (repo.ApprovalStatus, *authority.Approval) {
		if read == 1 {
			h.timers.expire()
			<-h.ownerCtx.Done()
		}
		return owner(read)
	}
	if out, err := h.svc.Refresh(context.Background(), RefreshCommand{Bound: 7 * time.Second}); err != nil || !out.NotAttempted || len(h.claimed) != 0 {
		t.Fatal("expired bound still refreshed", out, err, h.claimed)
	}
}

type slot struct {
	binding *authority.Binding
	calls   int
	held    []bool
	h       *harness
}

func (s *slot) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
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
			owner := &slot{binding: &authority.Binding{}, h: h}
			renewal := &Renewal{Owner: owner, Publication: h.svc.known.Publication, Host: connector.Host{ProfileID: "profile", BackendGeneration: "backend", ConnectorGeneration: 2}}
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

// The bound or the attached renewal selects the owner that is asked; with
// neither, the root's own publication is renewed. Attached overrides a bound one.
func TestRefreshAsksTheSelectedOwner(t *testing.T) {
	for name, tc := range map[string]struct {
		bind, bound, attach, attached bool
		asked                         string
	}{
		"bound renewal":          {bind: true, bound: true, attach: true, asked: "bound"},
		"nil bound renewal":      {bind: true, attach: true, asked: "own"},
		"attached renewal":       {attach: true, attached: true, asked: "attached"},
		"attached with none":     {attached: true, asked: "own"},
		"attached over a bound":  {bind: true, bound: true, attach: true, attached: true, asked: "attached"},
		"attached none over one": {bind: true, bound: true, attached: true, asked: "own"},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			bound, attachedOwner := &slot{h: h}, &slot{h: h}
			var renewal *Renewal
			if tc.bound {
				renewal = &Renewal{Owner: bound, Publication: h.svc.known.Publication}
			}
			if tc.attach {
				h.svc.renewal = &Renewal{Owner: attachedOwner, Publication: h.svc.known.Publication}
			}
			refresh := h.svc.Refresh
			if tc.bind {
				refresh = For(h.svc, renewal).Refresh
			}
			// A slot owner holds no binding, so only the own publication renews.
			_, err := refresh(context.Background(), RefreshCommand{Attached: tc.attached})
			asked := "own"
			switch {
			case bound.calls > 0 && attachedOwner.calls > 0:
				asked = "both"
			case bound.calls > 0:
				asked = "bound"
			case attachedOwner.calls > 0:
				asked = "attached"
			}
			if asked != tc.asked || (err == nil) != (asked == "own") || (h.svc.known.RefreshCount == 1) != (asked == "own") {
				t.Fatal(asked, err, h.svc.known.RefreshCount)
			}
		})
	}
}

// attachingTimers attaches another renewal while a bound is being made.
type attachingTimers struct {
	client.Timers
	attach func()
}

func (a attachingTimers) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	a.attach()
	return a.Timers.Timer(d)
}

// The attached renewal is read after the bound is made, so one attached
// meanwhile is the one that is asked.
func TestRefreshReadsTheAttachedRenewalAfterItsBound(t *testing.T) {
	h := renewable(t)
	bound, before, after := &slot{h: h}, &slot{h: h}, &slot{h: h}
	of := func(owner *slot) *Renewal { return &Renewal{Owner: owner, Publication: h.svc.known.Publication} }
	h.svc.renewal = of(before)
	h.svc.timers = attachingTimers{Timers: h.svc.timers, attach: func() { h.svc.renewal = of(after) }}
	_, _ = For(h.svc, of(bound)).Refresh(context.Background(), RefreshCommand{Attached: true, Bound: pollBound})
	if bound.calls != 0 || before.calls != 0 || after.calls != 1 {
		t.Fatal(bound.calls, before.calls, after.calls)
	}
}

// Attach replaces the attached renewal; Detach clears only the slot's own.
func TestAttachAndDetachKeepOneRenewal(t *testing.T) {
	h := newHarness(t)
	older, newer := &Renewal{}, &Renewal{}
	var olderRecord, newerRecord *Renewal
	attach := func(r *Renewal, record **Renewal) {
		if _, err := For(h.svc, r).AttachRenewal(context.Background(), AttachRenewalCommand{Attached: func() {
			if !mutexHeld(&h.state) {
				t.Fatal("attached outside R")
			}
			if h.svc.renewal != r {
				t.Fatal("the slot was told before the swap")
			}
			*record = r
		}}); err != nil {
			t.Fatal(err)
		}
	}
	detach := func(record *Renewal) {
		if err := h.svc.detachRenewal(func() *Renewal { return record }); err != nil {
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
	attach(older, &olderRecord)
	attach(nil, &olderRecord)
	if h.svc.renewal != nil || olderRecord != nil {
		t.Fatal("a nil renewal did not detach")
	}
	if err := h.svc.detachRenewal(nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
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
	owner := &slot{binding: &authority.Binding{}, h: h}
	renewal := &Renewal{Owner: owner, Publication: h.svc.known.Publication,
		Host: connector.Host{ProfileID: "profile", BackendGeneration: "backend", ConnectorGeneration: 2},
		Seal: connector.ExecutionCeiling{Participant: participant.Clone(), Approval: approval.Clone()}}
	h.svc.renewal = renewal
	return h, renewal, owner
}

// A slot refresh qualifies its original participant before the claim and
// checks the slot's own currentness at planning, qualification, publication
// and after the commit, never taking the root gates itself.
func TestRefreshRenewsTheAttachedSlot(t *testing.T) {
	h, renewal, owner := attached(t)
	if _, err := For(h.svc, renewal).Refresh(context.Background(), RefreshCommand{}); err != nil {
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
			out, err := For(h.svc, renewal).Refresh(context.Background(), RefreshCommand{})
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
			_, err := For(h.svc, renewal).Refresh(context.Background(), RefreshCommand{})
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
		status   repo.ApprovalStatus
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
			h.owner = func(n int) (repo.ApprovalStatus, *authority.Approval) {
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
			if tc.unknown && uncertain.Claimed != (tc.claimed == 1) {
				t.Fatal("whose write is not confirmed", uncertain.Claimed)
			}
			if tc.unknown && (uncertain.Error() != tc.cause.Error() || uncertain.Unwrap() != tc.cause) {
				t.Fatal("cause changed", uncertain.Error())
			}
		})
	}
}

// pollBound is the bound of one proactive tick.
const pollBound = 5 * time.Second

// tick is one refresh in flight under its own cancellable context, as the
// slot's renewal runs it: cancel then wait on done is what Close does.
type tick struct {
	cancel context.CancelFunc
	done   chan struct{}
	out    *RefreshResult
	err    error
}

func startTick(t *testing.T, h *harness, cmd RefreshCommand) *tick {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	k := &tick{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(k.done)
		k.out, k.err = h.svc.Refresh(ctx, cmd)
	}()
	return k
}

// returned reports whether the tick returns within d.
func (k *tick) returned(d time.Duration) bool {
	select {
	case <-k.done:
		return true
	case <-time.After(d):
		return false
	}
}

// waiting returns once the tick waits for a gate by timer. The limit lets a
// wait that no timer paces go on to fail its own assertion.
func waiting(h *harness) {
	limit := time.After(5 * time.Second)
	for {
		select {
		case d := <-h.timers.armed:
			if d == gateRetry {
				return
			}
		case <-limit:
			return
		}
	}
}

// heldGates are the two gates a refresh waits for, each held by another owner.
var heldGates = map[string]func(*harness) (release func()){
	"effects":           func(h *harness) func() { h.effects.Lock(); return h.effects.Unlock },
	"projection writer": func(h *harness) func() { h.projection.Lock(); return h.projection.Unlock },
	"projection reader": func(h *harness) func() { h.projection.RLock(); return h.projection.RUnlock },
}

// A poll that is cancelled or expires while another owner holds a gate returns
// while the gate is still held, with nothing read, claimed or written and the
// root still known. It keeps no gate and leaves no waiter behind, and the next
// poll renews once.
func TestRefreshPollGivesUpItsWaitForAGate(t *testing.T) {
	ends := map[string]func(*harness, *tick){
		"cancelled": func(_ *harness, k *tick) { k.cancel() },
		"expired":   func(h *harness, _ *tick) { h.timers.expireFirst() },
	}
	for gate, hold := range heldGates {
		for how, end := range ends {
			t.Run(gate+" "+how, func(t *testing.T) {
				h := renewable(t)
				h.timers.armed = make(chan time.Duration, 8)
				release := hold(h)
				k := startTick(t, h, RefreshCommand{Bound: pollBound})
				waiting(h)
				end(h, k)
				if !k.returned(2 * time.Second) {
					release()
					<-k.done
					t.Fatal("the poll outlived its end behind a held gate", k.err)
				}
				if k.err != nil || k.out == nil || !k.out.NotAttempted {
					t.Fatal(k.out, k.err)
				}
				if h.ownerReads != 0 || len(h.claimed) != 0 || len(h.renewed) != 0 || h.svc.unknown || h.svc.known.RefreshCount != 0 {
					t.Fatal(h.ownerReads, h.claimed, h.renewed, h.svc.unknown)
				}
				if made, stopped := h.timers.counts(); made != stopped {
					t.Fatal("timers left", made, stopped)
				}
				if gate != "effects" && mutexHeld(&h.effects) {
					t.Fatal("effects kept after the projection wait ended")
				}
				release()
				if mutexHeld(&h.effects) || !h.projection.TryLock() {
					t.Fatal("a gate was taken after the poll returned")
				}
				h.projection.Unlock()
				out, err := h.svc.Refresh(context.Background(), RefreshCommand{Bound: pollBound})
				if err != nil || out.NotAttempted || len(h.claimed) != 1 || len(h.renewed) != 1 || h.svc.known.RefreshCount != 1 {
					t.Fatal("the next poll did not renew once", out, err, h.claimed)
				}
			})
		}
	}
}

// A poll tries a held gate once per retry timer, and renews when a try finds it
// free.
func TestRefreshPollTakesAGateOnceItIsFree(t *testing.T) {
	for gate, hold := range heldGates {
		t.Run(gate, func(t *testing.T) {
			h := renewable(t)
			h.timers.armed = make(chan time.Duration, 8)
			release := hold(h)
			k := startTick(t, h, RefreshCommand{Bound: pollBound})
			waiting(h)
			if k.returned(20 * time.Millisecond) {
				t.Fatal("returned behind a held gate", k.out, k.err)
			}
			if made, _ := h.timers.counts(); made != 2 {
				release()
				t.Fatal("waited without its retry timer", made)
			}
			release()
			h.timers.expire()
			<-k.done
			if k.err != nil || k.out.NotAttempted || h.svc.known.RefreshCount != 1 {
				t.Fatal(k.out, k.err)
			}
		})
	}
}

// announcedProjection is announcedGate for P.
type announcedProjection struct {
	*sync.RWMutex
	entering chan struct{}
}

func (g announcedProjection) Lock() {
	close(g.entering)
	g.RWMutex.Lock()
}

// An owner-requested refresh has no bound and keeps its place in the queue: its
// cancellation does not take it out of a gate wait, and it refuses once it has
// the gate.
func TestRefreshOwnerRequestWaitsThroughCancellation(t *testing.T) {
	for name, hold := range map[string]func(*harness, chan struct{}) func(){
		"effects": func(h *harness, entering chan struct{}) func() {
			h.effects.Lock()
			h.svc.effects = &announcedGate{Mutex: &h.effects, entering: entering}
			return h.effects.Unlock
		},
		"projection writer": func(h *harness, entering chan struct{}) func() {
			h.projection.Lock()
			h.svc.projection = announcedProjection{&h.projection, entering}
			return h.projection.Unlock
		},
		"projection reader": func(h *harness, entering chan struct{}) func() {
			h.projection.RLock()
			h.svc.projection = announcedProjection{&h.projection, entering}
			return h.projection.RUnlock
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			entering := make(chan struct{})
			release := hold(h, entering)
			k := startTick(t, h, RefreshCommand{})
			select {
			case <-entering:
			case <-time.After(5 * time.Second):
				release()
				t.Fatal("an owner request did not queue for the gate")
			}
			k.cancel()
			if k.returned(50 * time.Millisecond) {
				release()
				t.Fatal("an owner request gave up its wait", k.err)
			}
			release()
			<-k.done
			if k.out != nil || !errors.Is(k.err, errUnavailable) || len(h.claimed) != 0 {
				t.Fatal(k.out, k.err, h.claimed)
			}
		})
	}
}

// loggedGate records the order the gates are taken and released in.
type loggedGate struct {
	RWGate
	name string
	log  *[]string
}

func (g loggedGate) Lock() {
	g.RWGate.Lock()
	*g.log = append(*g.log, "+"+g.name)
}

func (g loggedGate) TryLock() bool {
	taken := g.RWGate.TryLock()
	if taken {
		*g.log = append(*g.log, "+"+g.name)
	}
	return taken
}

func (g loggedGate) Unlock() {
	*g.log = append(*g.log, "-"+g.name)
	g.RWGate.Unlock()
}

// A refresh takes E before P and releases them in reverse, polled or not.
func TestRefreshReleasesItsGatesInReverseOrder(t *testing.T) {
	for name, bound := range map[string]time.Duration{"owner": 0, "poll": pollBound} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			var log []string
			h.svc.effects = loggedGate{&sync.RWMutex{}, "E", &log}
			h.svc.projection = loggedGate{&h.projection, "P", &log}
			if _, err := h.svc.Refresh(context.Background(), RefreshCommand{Bound: bound}); err != nil {
				t.Fatal(err)
			}
			if strings.Join(log, " ") != "+E +P -P -E" {
				t.Fatal(log)
			}
		})
	}
}

// endingGate ends the poll's bound at the moment the poll takes the gate.
type endingGate struct {
	RWGate
	timers *fakeTimers
	ended  func()
}

func (g endingGate) TryLock() bool {
	if !g.RWGate.TryLock() {
		return false
	}
	g.timers.expireFirst()
	g.ended()
	return true
}

// A poll whose bound ends just as it takes a gate is not attempted either: it
// claims nothing, keeps no gate, and the next poll renews once.
func TestRefreshPollEndingAsItTakesAGateIsNotAttempted(t *testing.T) {
	for _, gate := range []string{"effects", "projection"} {
		t.Run(gate, func(t *testing.T) {
			h := renewable(t)
			var ctx context.Context
			ending := func(inner RWGate) endingGate {
				return endingGate{inner, &h.timers, func() { <-ctx.Done() }}
			}
			var effects sync.RWMutex
			if gate == "effects" {
				h.svc.effects = ending(&effects)
			} else {
				h.svc.projection = ending(&h.projection)
			}
			bounded, stop := h.svc.bound(context.Background(), pollBound)
			defer stop()
			ctx = bounded
			out := &RefreshResult{}
			if err := h.svc.refresh(ctx, nil, true, out); err != nil || !out.NotAttempted || len(h.claimed) != 0 || len(h.renewed) != 0 {
				t.Fatal(out, err, h.claimed)
			}
			if mutexHeld(&h.effects) || !effects.TryLock() || !h.projection.TryLock() {
				t.Fatal("gate kept")
			}
			effects.Unlock()
			h.projection.Unlock()
			h.svc.effects, h.svc.projection, h.ownerReads = &h.effects, &h.projection, 0
			if out, err := h.svc.Refresh(context.Background(), RefreshCommand{Bound: pollBound}); err != nil || out.NotAttempted || len(h.claimed) != 1 || len(h.renewed) != 1 {
				t.Fatal("the next poll did not renew once", out, err, h.claimed)
			}
		})
	}
}

// Once a poll has claimed, its end hides nothing: a refusal stays an error and
// an unknown root stays unknown.
func TestRefreshPollEndingAfterItsClaimKeepsTheFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		cause   error
		unknown bool
	}{
		"refused": {cause: authority.Fail("COMPUTER_STORE_REFUSED", "authority-store")},
		"unknown": {cause: errUnknownIO, unknown: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			h.renewErr = tc.cause
			h.afterRenew = func() {
				h.timers.expireFirst()
				<-h.ownerCtx.Done()
			}
			out, err := h.svc.Refresh(context.Background(), RefreshCommand{Bound: pollBound})
			var uncertain *Uncertain
			if out != nil || !errors.Is(err, tc.cause) || errors.As(err, &uncertain) != tc.unknown || h.svc.unknown != tc.unknown || len(h.claimed) != 1 {
				t.Fatal(out, err, h.svc.unknown, h.claimed)
			}
		})
	}
}
