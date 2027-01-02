package workspace

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// AuthorizeReadDiagnosticQuery names the read whose grant is checked; a ranged
// read is refused.
type AuthorizeReadDiagnosticQuery ReadFileQuery

// AuthorizeReadDiagnosticResult is the digest that binds a diagnostic to the
// current grant and target.
type AuthorizeReadDiagnosticResult struct {
	Binding string
}

// AuthorizeReadDiagnostic checks the current read grant without opening a file.
// The second snapshot rechecks revocation and descriptor changes before return.
func (service *Service) AuthorizeReadDiagnostic(ctx context.Context, q AuthorizeReadDiagnosticQuery) (*AuthorizeReadDiagnosticResult, error) {
	s, err := service.take(ctx, q.Expected, authority.Read)
	if err != nil {
		return nil, err
	}
	if q.Range != nil {
		return nil, authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	caller := s.caller(q.WorkspaceID, q.RelativePath)
	admitted, err := s.admit(ctx, caller, authority.Read)
	if err != nil {
		return nil, err
	}
	if err := s.workspace.AuthorizeReadDiagnostic(ctx, clientport.ReadParams{
		Workspace:    cloneDescriptor(admitted.descriptor),
		RelativePath: q.RelativePath,
	}); err != nil {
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
