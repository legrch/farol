package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ExecutionCeilingQuery reads the sealed ceiling of a current owner.
type ExecutionCeilingQuery struct{}

// ExecutionCeilingResult is a deep copy of the seal.
type ExecutionCeilingResult struct {
	Ceiling connectordomain.ExecutionCeiling
}

// ExecutionCeiling exports a deep copy only after known original publication
// while this owner is current. Root alone maps it to execution's DTO, constructs
// the issuer once, and retains it through reconnect. Copies cannot mutate the
// stored seal or activate this owner; execution must keep using this exact owner,
// through Borrow, as CurrentTaskAdmission for every operation and final disclosure.
func (s *Service) ExecutionCeiling(ctx context.Context, _ ExecutionCeilingQuery) (*ExecutionCeilingResult, error) {
	var result *ExecutionCeilingResult
	err := s.withCurrent(ctx, func(b *authority.Binding) error {
		if b == nil {
			return failure()
		}
		result = &ExecutionCeilingResult{Ceiling: connectordomain.ExecutionCeiling{Participant: s.ceiling.Participant.Clone(), Approval: s.ceiling.Approval.Clone()}}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
