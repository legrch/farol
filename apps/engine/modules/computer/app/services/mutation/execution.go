package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func (s *ConnectorService) Execute(ctx context.Context, r ConnectorCommand) (*ConnectorResult, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	if err := validateOwnerRequest(OwnerCommand{WorkspaceID: r.WorkspaceID, Operation: r.Operation}); err != nil {
		return nil, err
	}
	op := convert(r.Operation)
	if op.Kind() != s.selected.Origin.Operation {
		return nil, invalid()
	}
	digest, err := s.engine.digester.Digest(client.MutationDigestInput{WorkspaceID: r.WorkspaceID, Operation: op.Clone()})
	if err != nil || !state.SHA256(digest) {
		return nil, authority.Fail("COMPUTER_MUTATION_FINGERPRINT_FAILED", "operation-store")
	}
	binding := state.Binding{Identity: s.selected.identity(), WorkspaceID: r.WorkspaceID,
		ComputerGeneration: s.selected.ComputerGeneration, RelativePath: op.Path(), Connector: s.selected.Origin, RequestDigest: digest}
	out, err := s.engine.executeBound(ctx, binding, op, nil)
	if err != nil {
		return nil, err
	}
	return connectorResponse(binding, out), nil
}

// refusedAsHeld reports that the engine's one attempt ran nothing because the
// journal already held the operation under another binding.
func (s *ConnectorService) refusedAsHeld() bool {
	if s == nil || s.engine == nil {
		return false
	}
	s.engine.gate.Lock()
	defer s.engine.gate.Unlock()
	return s.engine.refusedAsHeld
}

func connectorResponse(binding state.Binding, out *attemptResult) *ConnectorResult {
	return &ConnectorResult{OperationID: binding.Identity.OperationID, WorkspaceID: binding.WorkspaceID,
		RelativePath: binding.RelativePath, ComputerGeneration: binding.ComputerGeneration, Origin: binding.Connector,
		Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt, Failure: out.Failure}
}
