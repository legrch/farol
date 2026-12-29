package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// owner answers the positional shape of the recovery and recorder ports from
// the service operations. A refused operation has no value.
type owner struct{ service *Service }

func (o owner) Capture(ctx context.Context, binding handoff.Binding, id string, origin repo.CleanRetirement) (*handoff.Publication, error) {
	result, err := o.service.Capture(ctx, CaptureCommand{Binding: binding, HandoffID: id, Origin: origin})
	if err != nil {
		return nil, err
	}
	return &result.Publication, nil
}

func (o owner) Acknowledge(ctx context.Context, ack handoff.ACK) ([32]byte, error) {
	result, err := o.service.Acknowledge(ctx, AcknowledgeCommand{ACK: ack})
	if err != nil {
		return [32]byte{}, err
	}
	return result.Digest, nil
}

func (o owner) ObserveTerminal(ctx context.Context, terminal handoff.Terminal, confirm func(context.Context) error) error {
	observer := For(o.service, confirm)
	observer.host = true
	_, err := observer.ObserveTerminal(ctx, ObserveTerminalCommand{Terminal: terminal})
	return err
}

var (
	_ capability.RecoveryHandoff = owner{}
	_ capability.HandoffRecorder = owner{}
)
