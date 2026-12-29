package workspace

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type ReadQuery struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
	Range                             *Range
}

type ReadResult struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
	Text                              string
	Bytes                             uint64
	SHA256                            string
	FileSHA256                        string
	Page                              *Page
	// Physical and ApprovedPhysical are the live roots this read opened;
	// internal, so one operation's phases stay on one directory tree.
	Physical, ApprovedPhysical Root
}

func (s *Service) Read(ctx context.Context, request ReadQuery) (*ReadResult, error) {
	caller := caller{identity: authority.Identity{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch}, participantID: request.ParticipantID, workspaceID: request.WorkspaceID, relativePath: request.RelativePath}
	admitted, err := s.admit(ctx, caller, authority.Read)
	if err != nil {
		return nil, err
	}
	native := store.ReadRequest{Workspace: cloneDescriptor(admitted.descriptor), RelativePath: request.RelativePath}
	if request.Range != nil {
		native.Range = &store.Range{Offset: request.Range.Offset, Length: request.Range.Length}
	}
	result, err := s.workspace.Read(ctx, native)
	if err != nil {
		failure := nativeReadFailure(err)
		var classified *authority.Failure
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
		response = &ReadResult{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch, ParticipantID: request.ParticipantID, TurnID: request.TurnID, Generation: request.Generation, CallID: request.CallID, WorkspaceID: request.WorkspaceID, RelativePath: request.RelativePath, Text: result.Text, Bytes: result.Bytes, SHA256: result.SHA256, FileSHA256: result.FileSHA256,
			Physical:         Root{Path: result.Physical.Path, Device: result.Physical.Device, Inode: result.Physical.Inode},
			ApprovedPhysical: Root{Path: result.ApprovedPhysical.Path, Device: result.ApprovedPhysical.Device, Inode: result.ApprovedPhysical.Inode}}
		if result.Page != nil {
			response.Page = &Page{Offset: result.Page.Offset, Size: result.Page.Size}
			if result.Page.NextOffset != nil {
				next := *result.Page.NextOffset
				response.Page.NextOffset = &next
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

// Query and result types belong to this service, independently of native and
// wire DTOs.
type Range struct {
	Offset uint64
	Length uint32
}

type Page struct {
	Offset, Size uint64
	NextOffset   *uint64
}

func nativeReadFailure(err error) error {
	out := nativeFailure(err).(*authority.Failure)
	var classified *authority.Failure
	if errors.As(err, &classified) && classified != nil && classified.Code == "WORKSPACE_PATH_REFUSED" && classified.Source == "native-workspace" && authority.SafeWorkspaceReadDiagnostic(classified.Stage, classified.Reason) {
		out.Stage, out.Reason = classified.Stage, classified.Reason
	}
	return out
}
