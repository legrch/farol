package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	contract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
)

// Resolver is Task's published model policy.
type Resolver interface {
	Resolve(context.Context, contract.Request) (*contract.Response, error)
}

// Models resolves the saved Task model policy.
type Models struct{ Policy Resolver }

var _ peer.DocumentModels = Models{}

// Ready reports that the policy resolves a model for a Codex Task. A failure of
// the policy is not ready.
func (m Models) Ready(ctx context.Context, _ uint64, tasks any) bool {
	result, err := m.Policy.Resolve(ctx, contract.Request{Config: document.Compact(tasks), Selection: []byte(`{"harness":"codex"}`)})
	return err == nil && result.Status == "ready"
}
