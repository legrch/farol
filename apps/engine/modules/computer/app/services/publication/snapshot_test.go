package publication

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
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
	h.svc.known, h.svc.unknown = &rules.Known{Publication: wire.Publication{Fence: "1"}}, true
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

// Every read of the record is a copy of its renewed approval too: a reader
// that changes what it was handed changes nothing in the root.
func TestReadersCannotChangeTheRenewedApproval(t *testing.T) {
	for name, read := range map[string]func(*testing.T, *harness) *rules.Known{
		"snapshot": func(t *testing.T, h *harness) *rules.Known {
			out, err := h.svc.Snapshot(context.Background(), SnapshotQuery{})
			if err != nil {
				t.Fatal(err)
			}
			return out.Known
		},
		"current": func(t *testing.T, h *harness) *rules.Known {
			var known *rules.Known
			if err := Borrow(h.svc).WithCurrent(context.Background(), func(c rules.Current) error {
				known = c.Known
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			return known
		},
		"held": func(t *testing.T, h *harness) *rules.Known {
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
