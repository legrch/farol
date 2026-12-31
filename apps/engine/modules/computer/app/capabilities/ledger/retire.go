package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Retire blocks new admissions before judging the actual owner. Pending or
// unknown publication and memory-only results cannot be replaced by a fresh
// journal owner, even if visible disk bytes later look complete. A known
// durable result remains observable after clean restart; delivery ACK is
// separate.
func (r *Capability[M, P]) Retire(ctx context.Context) error {
	out, err := r.Freeze(ctx, FreezeCommand{Unknown: authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store")})
	if err != nil {
		return err
	}
	return out.Retired
}
