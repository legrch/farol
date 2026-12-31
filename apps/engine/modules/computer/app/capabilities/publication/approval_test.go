package publication

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// The Settings authority needs a native workspace before it judges the
// publication, so its absence is no publication refusal.
func TestSourceNeedsItsNativeBeforeThePublication(t *testing.T) {
	h := newLeasing(t)
	h.unmounted = true
	var refusal *publication.Refusal
	if lease, err := h.svc.Approval(t.Context(), leasePublication); lease != nil || err != errUnavailable {
		t.Fatal("native", lease, err)
	}
	h.unmounted = false
	if lease, err := h.svc.Approval(t.Context(), wire.Publication{Fence: "1"}); lease != nil || !errors.As(err, &refusal) {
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
	if got, err := approve(t.Context(), leasePublication); err != errUnavailable || got != nil {
		t.Fatal(got, err)
	}
}
