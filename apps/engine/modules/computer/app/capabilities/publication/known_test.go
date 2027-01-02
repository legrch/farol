package publication

import (
	"context"
	"reflect"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

func TestBorrowedReadsTheRootUnderTheCallersGates(t *testing.T) {
	h := newHarness(t)
	root := h.svc
	h.effects.Lock()
	h.state.Lock()
	if root.Known() != nil || root.Unknown() || root.Retiring() {
		t.Fatal("empty root")
	}
	h.svc.known = &publication.Known{
		Publication: identity.Publication{Fence: "4"},
		Approval: authority.Approval{
			OwnerID:      "owner",
			Capabilities: []authority.Capability{authority.Read},
		},
	}
	h.svc.unknown, h.svc.retiring = true, true
	known := root.Known()
	unknown, retiring := root.Unknown(), root.Retiring()
	h.state.Unlock()
	h.effects.Unlock()
	known.Approval.Capabilities[0] = authority.Write
	if known.Publication.Fence != "4" || known.Approval.OwnerID != "owner" || h.svc.known.Approval.Capabilities[0] != authority.Read || !unknown || !retiring {
		t.Fatal("record not copied", known, unknown, retiring)
	}
}

// The reads under a caller's gates read that gate's fields and take none.
func TestHeldReadsOnlyTheNamedGates(t *testing.T) {
	h := newHarness(t)
	h.effects.Lock()
	h.fence.Lock()
	h.state.Lock()
	h.svc.unknown, h.svc.retiring, h.svc.admissionBarred = true, true, true
	h.svc.known = &publication.Known{
		Publication:  identity.Publication{Fence: "4"},
		RefreshCount: 2,
	}
	known, unknown, retiring, barred := h.svc.Known(), h.svc.Unknown(), h.svc.Retiring(), h.svc.AdmissionBarred()
	h.state.Unlock()
	h.fence.Unlock()
	h.effects.Unlock()
	if known == h.svc.known || !reflect.DeepEqual(*known, *h.svc.known) || !unknown || !retiring || !barred {
		t.Fatal(known, unknown, retiring, barred)
	}
}

// Every read of the record is a copy of its renewed approval too: a reader
// that changes what it was handed changes nothing in the root.
func TestReadersCannotChangeTheRenewedApproval(t *testing.T) {
	for name, read := range map[string]func(*testing.T, *harness) *publication.Known{
		"snapshot": func(t *testing.T, h *harness) *publication.Known {
			known, _ := h.svc.snapshot()
			return known
		},
		"current": func(t *testing.T, h *harness) *publication.Known {
			var known *publication.Known
			if err := h.svc.WithCurrent(context.Background(), func(c publication.Current) error {
				known = c.Known
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			return known
		},
		"held": func(t *testing.T, h *harness) *publication.Known {
			h.state.Lock()
			defer h.state.Unlock()
			return h.svc.Known()
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			h.svc.known.Approval.Capabilities = []authority.Capability{authority.List}
			h.svc.known.Approval.Workspaces = []authority.ApprovedWorkspace{{
				WorkspaceID: "work",
				GitMetadata: &authority.GitMetadata{GitDirectory: "/work/.git"},
			}}
			stored := h.svc.known.Approval.Clone()
			h.owner = func(n int) (repoport.ApprovalStatus, *authority.Approval) {
				out := stored.Clone()
				if n == 2 {
					out = h.renewed[0].Clone()
				}
				return repoport.ApprovalStatus{
					Revision:        uint64(3 + n),
					Generation:      3,
					ApprovalPresent: true,
				}, &out
			}
			if _, err := h.svc.refreshOnce(context.Background(), refreshCommand{}, nil); err != nil {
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
