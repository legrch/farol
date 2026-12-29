package workspace

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// AuthorizeReadDiagnosticQuery names the read whose grant is checked; a ranged
// read is refused.
type AuthorizeReadDiagnosticQuery ReadQuery

// AuthorizeReadDiagnosticResult is the digest that binds a diagnostic to the
// current grant and target.
type AuthorizeReadDiagnosticResult struct{ Binding string }

// AuthorizeReadDiagnostic checks the current read grant without opening a file.
// The second snapshot rechecks revocation and descriptor changes before return.
func (s *Service) AuthorizeReadDiagnostic(ctx context.Context, request AuthorizeReadDiagnosticQuery) (*AuthorizeReadDiagnosticResult, error) {
	if request.Range != nil {
		return nil, authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	caller := caller{identity: authority.Identity{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch}, participantID: request.ParticipantID, workspaceID: request.WorkspaceID, relativePath: request.RelativePath}
	admitted, err := s.admit(ctx, caller, authority.Read)
	if err != nil {
		return nil, err
	}
	if err := s.workspace.AuthorizeReadDiagnostic(ctx, store.ReadRequest{Workspace: cloneDescriptor(admitted.descriptor), RelativePath: request.RelativePath}); err != nil {
		return nil, nativeFailure(err)
	}
	var binding string
	var bindingErr error
	if err := s.disclose(ctx, caller, *admitted, func() { binding, bindingErr = s.readDiagnosticBinding(caller, *admitted) }); err != nil {
		return nil, err
	}
	if bindingErr != nil {
		return nil, bindingErr
	}
	return &AuthorizeReadDiagnosticResult{Binding: binding}, nil
}

func (s *Service) readDiagnosticBinding(c caller, a admission) (string, error) {
	binding, err := s.workspace.BindReadDiagnostic(store.ReadRequest{Workspace: cloneDescriptor(a.descriptor), RelativePath: c.relativePath},
		store.ReadDiagnosticSnapshot{WorkspaceID: c.workspaceID, RelativePath: c.relativePath, AuthorityID: a.authorityID, ComputerID: a.computerID,
			Identity: c.identity, ParticipantID: c.participantID, ComputerGeneration: a.computerGeneration, Mode: a.mode, Descriptor: cloneDescriptor(a.descriptor)})
	if err != nil || !digest.Valid(binding) {
		return "", authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return binding, nil
}
