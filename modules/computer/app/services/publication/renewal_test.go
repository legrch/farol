package publication

import (
	"context"
	"errors"
	"testing"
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
	if len(h.timers.bounds) != 1 || h.timers.bounds[0] != readbackBound || h.timers.stopped != 1 || len(h.participants) != 0 {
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
		"generation":    {edit: func(h *harness) { h.svc.known.Approval.Generation = 4 }, want: unavailable},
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
			_, err := h.svc.WithRenewalCurrent(context.Background(), WithRenewalCurrentQuery{Renewal: renewal, Inspect: func() error { called = true; return nil }})
			if (err == nil) != tc.ok || called != tc.ok || owner.calls != 1 || (!tc.ok && !errors.Is(err, errUnavailable)) {
				t.Fatal(err, called, owner.calls)
			}
		})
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
