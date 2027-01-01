package workspace

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type ReadQuery struct {
	Expected authority.Binding

	WorkspaceID, RelativePath string
	Range                     *workspace.Range
}

type ReadResult struct {
	Text       string
	Bytes      uint64
	SHA256     string
	FileSHA256 string
	Page       *workspace.Page
	// Physical and ApprovedPhysical are the live roots this read opened;
	// internal, so one operation's phases stay on one directory tree.
	Physical, ApprovedPhysical workspace.Root
}

func (service *Service) Read(ctx context.Context, q ReadQuery) (*ReadResult, error) {
	s, err := service.take(ctx, q.Expected, authority.Read)
	if err != nil {
		return nil, err
	}
	return s.read(ctx, q)
}

func (s leased) read(ctx context.Context, q ReadQuery) (*ReadResult, error) {
	caller := s.caller(q.WorkspaceID, q.RelativePath)
	admitted, err := s.admit(ctx, caller, authority.Read)
	if err != nil {
		return nil, err
	}
	native := client.ReadRequest{Workspace: cloneDescriptor(admitted.descriptor), RelativePath: q.RelativePath}
	if q.Range != nil {
		native.Range = new(*q.Range)
	}
	result, err := s.workspace.Read(ctx, native)
	if err != nil {
		failure := nativeReadFailure(err)
		var classified *domain.AuthorityFailure
		if errors.As(failure, &classified) && classified.Stage != "" {
			// A diagnostic is information about the target. Recheck the same
			// authority used for successful disclosure before returning it.
			var bindingErr error
			if err := s.disclose(ctx, caller, *admitted, func() { classified.DiagnosticBinding, bindingErr = s.readDiagnosticBinding(caller, *admitted) }); err != nil {
				return nil, err
			}
			if bindingErr != nil {
				// The original refusal is still authoritative; without its
				// binding the detailed diagnostic cannot be retained safely.
				classified.Stage, classified.Reason, classified.DiagnosticBinding = "", "", ""
			}
		}
		return nil, failure
	}
	if result == nil {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	var response *ReadResult
	err = s.disclose(ctx, caller, *admitted, func() {
		response = &ReadResult{Text: result.Text, Bytes: result.Bytes, SHA256: result.SHA256, FileSHA256: result.FileSHA256,
			Physical: result.Physical, ApprovedPhysical: result.ApprovedPhysical, Page: result.Page.Clone()}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}
