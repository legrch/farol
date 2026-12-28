package publication

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The Settings authority needs the owner read and a native workspace before it
// judges the publication, so their absence is no publication refusal.
func TestSourceNeedsItsPartsBeforeThePublication(t *testing.T) {
	h := newLeasing(t)
	complete := Source{Root: h.svc, Approvals: true, Native: struct{ store.Workspace }{}}
	blind, unmounted := complete, complete
	blind.Approvals, unmounted.Native = false, nil
	var refusal *Refusal
	for name, source := range map[string]Source{"approvals": blind, "native": unmounted} {
		if lease, err := source.Approval(t.Context(), leasePublication); lease != nil || err != errUnavailable {
			t.Fatal(name, lease, err)
		}
	}
	if lease, err := complete.Approval(t.Context(), connector.Publication{Fence: "1"}); lease != nil || !errors.As(err, &refusal) {
		t.Fatal("unpublished receipt", lease, err)
	}
	if lease, err := complete.Approval(t.Context(), leasePublication); lease == nil || err != nil {
		t.Fatal(lease, err)
	}
}
