package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ExecutionCeiling exports a deep copy only after known original publication
// while this owner is current. Root alone maps it to execution's DTO, constructs
// the issuer once, and retains it through reconnect. Copies cannot mutate the
// stored seal or activate this owner; execution must keep using this exact owner,
// as CurrentTaskAdmission for every operation and final disclosure.
func (c *Capability) ExecutionCeiling(ctx context.Context) (*connectordomain.ExecutionCeiling, error) {
	var result *connectordomain.ExecutionCeiling
	err := c.withCurrent(ctx, func(b *authority.Binding) error {
		if b == nil {
			return failure()
		}
		result = &connectordomain.ExecutionCeiling{Participant: c.ceiling.Participant.Clone(), Approval: c.ceiling.Approval.Clone()}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
