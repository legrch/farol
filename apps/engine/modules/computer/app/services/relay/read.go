package relay

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

var (
	errResultUnknown = errors.New("chat_computer_result_unknown")
	errResultCrossed = errors.New("chat_computer_result_crossed")
)

// ReadCommand asks for one file read of one relay call. Seal encodes the result
// and issues its receipt under the given receipt identity.
type ReadCommand struct {
	OperationID, Handle               string
	CallID, WorkspaceID, RelativePath string
	Seal                              func(capability.RelayContent, string) (capability.RelayReceipt, error)
}

// ReadResult reports that the receipt Seal issued is now returnable.
type ReadResult struct{}

// Read reserves the call, reads once and keeps the receipt of what was sealed.
// Any failure leaves the turn's chain closed.
func (s *Service) Read(ctx context.Context, cmd ReadCommand) (*ReadResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.deps.Unavailable()
	}
	selected, correlation, id, err := s.identify(ctx, cmd.Handle)
	if err != nil {
		return nil, err
	}
	entry, chain, route, err := s.reserve(selected, cmd.Handle, cmd.CallID)
	if err != nil {
		return nil, err
	}
	binding := correlation.Binding()
	content, call, route, err := s.consult(ctx, selected, correlation, capability.RelayInvocation{OperationID: cmd.OperationID, Binding: binding, CallID: cmd.CallID, WorkspaceID: cmd.WorkspaceID}, cmd.RelativePath, route)
	if err != nil {
		return nil, err
	}
	if content == nil || call == nil || ctx.Err() != nil {
		return nil, errResultUnknown
	}
	if content.OwnerID != binding.OwnerID || content.SessionID != binding.SessionID || content.TaskID != binding.TaskID || content.TaskEpoch != binding.TaskEpoch || content.ParticipantID != binding.ParticipantID || content.TurnID != binding.TurnID || content.Generation != binding.TurnGeneration || content.CallID != cmd.CallID || content.WorkspaceID != cmd.WorkspaceID || content.RelativePath != cmd.RelativePath || content.Paged {
		return nil, errResultCrossed
	}
	receipt, err := cmd.Seal(*content, id)
	if err != nil {
		return nil, err
	}
	s.deps.Table.Lock()
	defer s.deps.Table.Unlock()
	entry.receipt, entry.correlation, entry.call = receipt, correlation, call
	// The route is the original ceiling and current owner; every operation
	// reacquires its own lease from the live Computer and Chat owners.
	chain.route = route
	return &ReadResult{}, nil
}

// consult is the Computer join of one read call. The Chat request is durable
// before membership or workspace access. Only the returned call may later
// acknowledge the exact host return; a known read is not that acknowledgement.
// A nil route attaches the turn; a later call keeps the original one.
func (s *Service) consult(ctx context.Context, selected peer.RelayTurn, correlation peer.RelayCorrelation, request capability.RelayInvocation, relativePath string, route capability.RelayRoute) (*capability.RelayContent, peer.RelayCall, capability.RelayRoute, error) {
	if ctx == nil || ctx.Err() != nil || selected == nil || !s.deps.ValidID(request.OperationID) || !s.deps.ValidID(request.CallID) || !s.deps.ValidID(request.WorkspaceID) {
		return nil, nil, nil, s.deps.Unavailable()
	}
	current, err := selected.Open()
	if err != nil {
		return nil, nil, nil, err
	}
	if err = current.Check(ctx, request.Binding); err != nil {
		return nil, nil, nil, err
	}
	call, err := selected.Begin(ctx, correlation, request.CallID)
	if err != nil {
		return nil, nil, nil, err
	}
	if route == nil {
		route, err = s.bind(ctx, request.OperationID, request.Binding, current, []string{request.WorkspaceID}, false)
	} else {
		// Keep the original route even after withdrawal; its lease checks must
		// refuse. Never repair it by re-publication, re-admission or restoration.
		err = s.deps.Claim(request.OperationID)
	}
	if err != nil {
		return nil, call, nil, err
	}
	content, err := route.Read(ctx, request, relativePath)
	return content, call, route, err
}
