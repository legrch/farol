package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Retire blocks new admissions before judging the actual owner. Pending or
// unknown publication and memory-only results cannot be replaced by a fresh
// journal owner, even if visible disk bytes later look complete. A known
// durable result remains observable after clean restart; delivery ACK is
// separate.
func (r *Capability[M, P, S]) Retire(ctx context.Context, parent capability.SelfTestParent) error {
	return retire(ctx, parent, r)
}

// freezer is the one record a retirement freezes.
type freezer interface {
	Freeze(context.Context, FreezeCommand) (*FreezeResult, error)
}

func retire(ctx context.Context, parent capability.SelfTestParent, ledger freezer) error {
	// A parent that did not confirm its closure may still be running.
	idle, err := parent.CloseParent(ctx)
	out, err := ledger.Freeze(ctx, FreezeCommand{Unconfirmed: err != nil || !idle,
		Unknown: authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store")})
	if err != nil {
		return err
	}
	return out.Retired
}
