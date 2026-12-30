package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func (s *ConnectorService) Execute(ctx context.Context, r ConnectorCommand) (*ConnectorResult, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	edit, err := folder.NewEdit(r.WorkspaceID, convert(r.Operation))
	if err != nil {
		return nil, err
	}
	return s.execute(ctx, edit)
}

func (s *ConnectorService) execute(ctx context.Context, edit folder.Edit) (*ConnectorResult, error) {
	if edit.Kind() != s.selected.Origin.Operation {
		return nil, invalid()
	}
	binding, err := s.engine.bind(edit, s.selected.identity(), s.selected.ComputerGeneration, s.selected.Origin)
	if err != nil {
		return nil, err
	}
	out, err := s.engine.executeBound(ctx, binding, edit.Operation(), nil)
	if err != nil {
		return nil, err
	}
	return connectorResponse(binding, out), nil
}

func (s *Service) bind(edit folder.Edit, id state.Identity, generation uint64, origin state.ConnectorOrigin) (state.Binding, error) {
	digest, err := s.digester.Digest(client.MutationDigestInput{WorkspaceID: edit.Workspace(), Operation: edit.Operation()})
	if err != nil || !state.SHA256(digest) {
		return state.Binding{}, authority.Fail("COMPUTER_MUTATION_FINGERPRINT_FAILED", "operation-store")
	}
	return edit.Binding(id, generation, origin, digest), nil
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
