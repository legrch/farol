package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// Borrow returns the view of s. A nil s refuses as the Service does.
func Borrow(s *Service) Borrowed { return Borrowed{s: s} }

// Borrowed presents one Service as the participant owner its slot's Open and
// Close borrow, and as the current execution admission of its route: neither
// port shares the Service's operation shape, and the session service may not
// import this package. It adds no check and no state.
type Borrowed struct{ s *Service }

var (
	_ capability.ConnectorParticipant = Borrowed{}
	_ peer.CurrentTaskAdmission       = Borrowed{}
)

// WithCurrent is Service.WithCurrent.
func (b Borrowed) WithCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	_, err := b.s.WithCurrent(ctx, WithCurrentCommand{Inspect: inspect})
	return err
}

// Publish is Service.Publish.
func (b Borrowed) Publish(ctx context.Context) error {
	_, err := b.s.Publish(ctx, PublishCommand{})
	return err
}

// Resume is Service.Resume.
func (b Borrowed) Resume(ctx context.Context) error {
	_, err := b.s.Resume(ctx, ResumeCommand{})
	return err
}

// ExecutionCeiling is Service.ExecutionCeiling. A refusal returns no ceiling.
func (b Borrowed) ExecutionCeiling(ctx context.Context) (*connector.ExecutionCeiling, error) {
	out, err := b.s.ExecutionCeiling(ctx, ExecutionCeilingQuery{})
	if err != nil {
		return nil, err
	}
	return &out.Ceiling, nil
}

// Reconnect is Service.Reconnect. A refusal returns no binding.
func (b Borrowed) Reconnect(ctx context.Context) (*authority.Binding, error) {
	out, err := b.s.Reconnect(ctx, ReconnectQuery{})
	if err != nil {
		return nil, err
	}
	return &out.Binding, nil
}

// Withdraw is Service.Withdraw.
func (b Borrowed) Withdraw(ctx context.Context) error {
	_, err := b.s.Withdraw(ctx, WithdrawCommand{})
	return err
}

// WithdrawOriginalStop is Service.WithdrawOriginalStop.
func (b Borrowed) WithdrawOriginalStop(ctx context.Context, parentID string) error {
	_, err := b.s.WithdrawOriginalStop(ctx, WithdrawOriginalStopCommand{ParentID: parentID})
	return err
}

// Release is Service.Release.
func (b Borrowed) Release(ctx context.Context) error {
	_, err := b.s.Release(ctx, ReleaseCommand{})
	return err
}

// ConfirmOwnerStop is Service.ConfirmOwnerStop.
func (b Borrowed) ConfirmOwnerStop(ctx context.Context) error {
	_, err := b.s.ConfirmOwnerStop(ctx, ConfirmOwnerStopCommand{})
	return err
}
