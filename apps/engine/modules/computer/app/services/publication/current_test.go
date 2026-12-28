package publication

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// announcedGate announces the first Lock before it blocks.
type announcedGate struct {
	*sync.Mutex
	entering chan struct{}
	once     sync.Once
}

func (g *announcedGate) Lock() {
	g.once.Do(func() { close(g.entering) })
	g.Mutex.Lock()
}

// Snapshot copies the record and the uncertainty under R; a reader never holds the live record.
func TestSnapshotCopiesUnderTheStateGate(t *testing.T) {
	h := newHarness(t)
	h.svc.known, h.svc.unknown = &Known{Publication: connector.Publication{Fence: "1"}}, true
	gate := &announcedGate{Mutex: &h.state, entering: make(chan struct{})}
	h.svc.state = gate
	h.state.Lock()
	done := make(chan *SnapshotResult, 1)
	go func() {
		out, _ := h.svc.Snapshot(context.Background(), SnapshotQuery{})
		done <- out
	}()
	select {
	case <-gate.entering:
	case <-done:
		t.Fatal("Snapshot did not take R")
	}
	if len(done) != 0 {
		t.Fatal("Snapshot did not wait for R")
	}
	h.state.Unlock()
	out := <-done
	if out.Known == nil || out.Known == h.svc.known || out.Known.Publication.Fence != "1" || !out.Unknown {
		t.Fatal(out)
	}
	h.svc.known = nil
	if out, _ := h.svc.Snapshot(context.Background(), SnapshotQuery{}); out.Known != nil {
		t.Fatal("absent record copied", out.Known)
	}
}

// WithCurrent holds F, then R, across one inspection of a copy, and returns
// its refusal unchanged.
func TestWithCurrentInspectsUnderTheFenceAndStateGates(t *testing.T) {
	h := newHarness(t)
	h.svc.revision, h.svc.active, h.svc.exhausted, h.svc.unknown = 3, true, true, true
	h.svc.known = &Known{Publication: connector.Publication{Fence: "3"}, RefreshCount: 2}
	var seen Current
	var fence, state bool
	if _, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{Inspect: func(c Current) error {
		seen, fence, state = c, mutexHeld(&h.fence), mutexHeld(&h.state)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if !fence || !state || seen.Revision != 3 || !seen.Active || !seen.Exhausted || !seen.Unknown || seen.Known == h.svc.known ||
		seen.Known.Publication.Fence != "3" || seen.Known.RefreshCount != 2 {
		t.Fatal(seen, fence, state)
	}
	refused := errors.New("refused")
	if out, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{Inspect: func(Current) error { return refused }}); out != nil || !errors.Is(err, refused) {
		t.Fatal(out, err)
	}
	if out, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{}); out != nil || !errors.Is(err, errUnavailable) {
		t.Fatal(out, err)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("gate left held")
	}
}

// HoldEffects serializes one effect with the effects gate.
func TestHoldEffectsRunsUnderTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	held := false
	if _, err := h.svc.HoldEffects(context.Background(), HoldEffectsCommand{Run: func() error { held = mutexHeld(&h.effects); return nil }}); err != nil || !held {
		t.Fatal(err, held)
	}
	refused := errors.New("refused")
	if out, err := h.svc.HoldEffects(context.Background(), HoldEffectsCommand{Run: func() error { return refused }}); out != nil || !errors.Is(err, refused) {
		t.Fatal(out, err)
	}
	if out, err := h.svc.HoldEffects(context.Background(), HoldEffectsCommand{}); out != nil || !errors.Is(err, errUnavailable) {
		t.Fatal(out, err)
	}
	if mutexHeld(&h.effects) {
		t.Fatal("effects left held")
	}
}

// Every read of the record is a copy of its renewed approval too: a reader
// that changes what it was handed changes nothing in the root.
func TestReadersCannotChangeTheRenewedApproval(t *testing.T) {
	for name, read := range map[string]func(*testing.T, *harness) *Known{
		"snapshot": func(t *testing.T, h *harness) *Known {
			out, err := h.svc.Snapshot(context.Background(), SnapshotQuery{})
			if err != nil {
				t.Fatal(err)
			}
			return out.Known
		},
		"current": func(t *testing.T, h *harness) *Known {
			var known *Known
			if _, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{Inspect: func(c Current) error {
				known = c.Known
				return nil
			}}); err != nil {
				t.Fatal(err)
			}
			return known
		},
		"held": func(t *testing.T, h *harness) *Known {
			h.state.Lock()
			defer h.state.Unlock()
			out, err := h.svc.Held(context.Background(), HeldQuery{State: true, Known: true})
			if err != nil {
				t.Fatal(err)
			}
			return out.Known
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			h.svc.known.Approval.Capabilities = []authority.Capability{authority.List}
			h.svc.known.Approval.Workspaces = []authority.ApprovedWorkspace{{WorkspaceID: "work", GitMetadata: &authority.GitMetadata{GitDirectory: "/work/.git"}}}
			stored := h.svc.known.Approval.Clone()
			h.owner = func(n int) (repo.ApprovalStatus, *authority.Approval) {
				out := stored.Clone()
				if n == 2 {
					out = h.renewed[0].Clone()
				}
				return repo.ApprovalStatus{Revision: uint64(3 + n), Generation: 3, ApprovalPresent: true}, &out
			}
			if _, err := h.svc.Refresh(context.Background(), RefreshCommand{}); err != nil {
				t.Fatal(err)
			}
			first := read(t, h)
			first.Current.Generation = 99
			first.Current.ExpiresAt = first.Current.ExpiresAt.Add(time.Hour)
			first.Current.Capabilities[0] = authority.Write
			first.Current.Workspaces[0].GitMetadata.GitDirectory = "/other"
			second := read(t, h)
			if second.Current == first.Current || second.Current.Generation != 3 || !second.Current.ExpiresAt.Equal(renewalNow.Add(authority.TaskGrantLifetime)) ||
				second.Current.Capabilities[0] != authority.List || second.Current.Workspaces[0].GitMetadata.GitDirectory != "/work/.git" {
				t.Fatalf("a reader changed the record: %+v", *second.Current)
			}
		})
	}
}

func TestKnownFenceIsAbsentWithoutARecord(t *testing.T) {
	var absent *Known
	if fence, published := absent.Fence(); published || fence != "" {
		t.Fatal(fence, published)
	}
	if fence, published := (&Known{Publication: connector.Publication{Fence: "7"}}).Fence(); !published || fence != "7" {
		t.Fatal(fence, published)
	}
	if fence, published := (&Known{}).Fence(); !published || fence != "" {
		t.Fatal("a record without a fence is still a record", fence, published)
	}
}

// Identity is read from the root on each call and takes no gate, so a neighbor
// may ask it while the root's gates are held.
func TestIdentityReadsTheRootEachTimeWithoutAGate(t *testing.T) {
	h := newHarness(t)
	h.identity = authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	h.fence.Lock()
	defer h.fence.Unlock()
	h.state.Lock()
	defer h.state.Unlock()
	for _, owner := range []string{"owner", "changed"} {
		h.identity.OwnerID = owner
		if out, err := h.svc.Identity(context.Background(), IdentityQuery{}); err != nil || out.Identity != h.identity {
			t.Fatal(out, err)
		}
	}
}
