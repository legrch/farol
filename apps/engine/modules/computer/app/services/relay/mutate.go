package relay

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

var (
	errMutationUnknown   = errors.New("chat_computer_mutation_result_unknown")
	errMutationUnsettled = errors.New("chat_computer_mutation_result_unsettled")
)

// MutateCommand asks for one mutation of one relay call. Verify maps the outcome
// and refuses one that does not answer its attempt; Seal then encodes what
// Verify mapped and issues its receipt under the given receipt identity.
type MutateCommand struct {
	OperationID, Handle string
	CallID, WorkspaceID string
	Mutation            capability.RelayMutation
	Verify              func(capability.RelayOperation, capability.RelayOutcome) error
	Seal                func(string) (capability.RelayReceipt, error)
}

// MutateResult reports that the receipt Seal issued is now returnable.
type MutateResult struct{}

// Mutate reserves the call and runs one attempt. A partial or uncertain attempt
// stays retained for observation only: it never gets a receipt or a replacement
// execution owner.
func (s *Service) Mutate(ctx context.Context, cmd MutateCommand) (*MutateResult, error) {
	if ctx == nil || ctx.Err() != nil || !s.writable() {
		return nil, s.deps.Invalid()
	}
	selected, correlation, id, err := s.identify(ctx, cmd.Handle)
	if err != nil {
		return nil, err
	}
	entry, chain, route, err := s.reserve(selected, cmd.Handle, cmd.CallID)
	if err != nil {
		return nil, err
	}
	joined, err := s.perform(ctx, selected, correlation, capability.RelayInvocation{OperationID: cmd.OperationID, Binding: correlation.Binding(), CallID: cmd.CallID, WorkspaceID: cmd.WorkspaceID}, cmd.Mutation, route)
	s.deps.Table.Lock()
	if joined != nil {
		entry.operation, entry.call, chain.route = joined.operation, joined.call, joined.route
	}
	entry.correlation = correlation
	s.deps.Table.Unlock()
	if err != nil {
		return nil, err
	}
	if joined == nil || joined.call == nil || ctx.Err() != nil {
		return nil, errMutationUnknown
	}
	if err = cmd.Verify(joined.operation, joined.outcome); err != nil {
		return nil, err
	}
	// A known in-memory result is useful evidence, not a durable settled chain.
	// Publication-unknown, prepared and native-unknown stay closed without a
	// receipt.
	if phase, publication := joined.outcome.Published(); publication != "durable" || phase == "outcome_unknown" {
		return nil, errMutationUnsettled
	}
	receipt, err := cmd.Seal(id)
	if err != nil {
		return nil, err
	}
	s.deps.Table.Lock()
	defer s.deps.Table.Unlock()
	entry.receipt = receipt
	return &MutateResult{}, nil
}

// attempt is what one mutation call reached, however far it got.
type attempt struct {
	operation capability.RelayOperation
	call      peer.RelayCall
	route     capability.RelayRoute
	outcome   capability.RelayOutcome
}

// perform is the Computer join of one mutation call, distinct from the tools an
// external caller executes. Chat intent, Computer admission, native effect,
// terminal journal publication and the actual relay return are separate facts.
// Nothing is returned before the Chat request is durable.
func (s *Service) perform(ctx context.Context, selected peer.RelayTurn, correlation peer.RelayCorrelation, request capability.RelayInvocation, mutation capability.RelayMutation, route capability.RelayRoute) (*attempt, error) {
	if ctx == nil || ctx.Err() != nil || selected == nil || !s.deps.ValidID(request.OperationID) || !s.deps.ValidID(request.CallID) || !s.deps.ValidID(request.WorkspaceID) || mutation == nil || !s.writable() {
		return nil, s.deps.Invalid()
	}
	if err := mutation.Check(ctx, request); err != nil {
		return nil, err
	}
	current, err := selected.Open()
	if err != nil {
		return nil, err
	}
	if err = current.Check(ctx, request.Binding); err != nil {
		return nil, err
	}
	call, err := selected.Begin(ctx, correlation, request.CallID)
	if err != nil {
		return nil, err
	}
	joined := &attempt{call: call, route: route}
	if route == nil {
		joined.route, err = s.bind(ctx, request.OperationID, request.Binding, current, []string{request.WorkspaceID}, true)
	} else {
		err = s.deps.Claim(request.OperationID)
	}
	if err != nil {
		return joined, err
	}
	operation, err := joined.route.Select(ctx, request, mutation, s.deps.Mutations)
	if err != nil {
		return joined, err
	}
	joined.operation = operation
	joined.outcome, err = operation.Execute(ctx)
	return joined, err
}
