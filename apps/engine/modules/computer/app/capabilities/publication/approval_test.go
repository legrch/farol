package publication

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// The Settings authority needs a native workspace before it judges the
// publication, so its absence is no publication refusal.
func TestSourceNeedsItsNativeBeforeThePublication(t *testing.T) {
	h := newLeasing(t)
	h.unmounted = true
	var refusal *domain.PublicationRefusal
	if lease, err := h.svc.Approval(t.Context(), leasePublication); lease != nil || !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("native", lease, err)
	}
	h.unmounted = false
	if lease, err := h.svc.Approval(t.Context(), identity.Publication{Fence: "1"}); lease != nil || !errors.As(err, &refusal) {
		t.Fatal("unpublished receipt", lease, err)
	}
	if lease, err := h.svc.Approval(t.Context(), leasePublication); lease == nil || err != nil {
		t.Fatal(lease, err)
	}
}

func TestCurrentAuthorityFollowsLossOfTheNativeWorkspace(t *testing.T) {
	h := newLeasing(t)
	approve := h.svc.Approval
	if got, err := approve(t.Context(), leasePublication); err != nil || got == nil {
		t.Fatal(got, err)
	}
	h.unmounted = true
	if got, err := approve(t.Context(), leasePublication); !errors.As(err, new(*domain.WorkspaceFailure)) || got != nil {
		t.Fatal(got, err)
	}
}
