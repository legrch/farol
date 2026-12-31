package publication

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// The Settings authority needs a native workspace before it judges the
// publication, so its absence is no publication refusal.
func TestSourceNeedsItsNativeBeforeThePublication(t *testing.T) {
	h := newLeasing(t)
	complete := Source{Root: h.svc, Native: struct{ store.Workspace }{}}
	unmounted := complete
	unmounted.Native = nil
	var refusal *rules.Refusal
	if lease, err := unmounted.Approval(t.Context(), leasePublication); lease != nil || err != errUnavailable {
		t.Fatal("native", lease, err)
	}
	if lease, err := complete.Approval(t.Context(), wire.Publication{Fence: "1"}); lease != nil || !errors.As(err, &refusal) {
		t.Fatal("unpublished receipt", lease, err)
	}
	if lease, err := complete.Approval(t.Context(), leasePublication); lease == nil || err != nil {
		t.Fatal(lease, err)
	}
}

func TestCurrentAuthorityFollowsLossOfTheNativeWorkspace(t *testing.T) {
	h := newLeasing(t)
	var native store.Files
	approve := CurrentAuthority(h.svc, func() store.Files { return native })
	native = struct{ store.Files }{}
	if got, err := approve(t.Context(), leasePublication); err != nil || got == nil {
		t.Fatal(got, err)
	}
	native = nil
	if got, err := approve(t.Context(), leasePublication); err != errUnavailable || got != nil {
		t.Fatal(got, err)
	}
}
