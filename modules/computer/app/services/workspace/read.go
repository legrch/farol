package workspace

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/store"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/pkg/kernel/domain/digest"
)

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
	Page                              *Page
	// Physical and ApprovedPhysical are the live roots this read opened;
	// internal, so one operation's phases stay on one directory tree.
	Physical, ApprovedPhysical Root
}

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
	policy, ok := s.workspace.(store.ReadDiagnosticPolicy)
	if !ok {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	if err := policy.AuthorizeReadDiagnostic(ctx, store.ReadRequest{Workspace: cloneDescriptor(admitted.descriptor), RelativePath: request.RelativePath}); err != nil {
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
	value := struct {
		WorkspaceID, RelativePath, AuthorityID, ComputerID string
		Identity                                           authority.Identity
		ParticipantID                                      string
		ComputerGeneration                                 uint64
		Mode                                               authority.Mode
		Descriptor                                         store.Descriptor
	}{c.workspaceID, c.relativePath, a.authorityID, a.computerID, c.identity, c.participantID, a.computerGeneration, a.mode, a.descriptor}
	raw, err := json.Marshal(value)
	policy, ok := s.workspace.(store.ReadDiagnosticPolicy)
	if err != nil || !ok {
		return "", authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	binding, err := policy.BindReadDiagnostic(store.ReadRequest{Workspace: cloneDescriptor(a.descriptor), RelativePath: c.relativePath}, raw)
	if err != nil || !digest.Valid(binding) {
		return "", authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return binding, nil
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
		response = &ReadResult{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch, ParticipantID: request.ParticipantID, TurnID: request.TurnID, Generation: request.Generation, CallID: request.CallID, WorkspaceID: request.WorkspaceID, RelativePath: request.RelativePath, Text: result.Text, Bytes: result.Bytes, SHA256: result.SHA256,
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

func nativeReadFailure(err error) error {
	out := nativeFailure(err).(*authority.Failure)
	var classified *authority.Failure
	if errors.As(err, &classified) && classified != nil && classified.Code == "WORKSPACE_PATH_REFUSED" && classified.Source == "native-workspace" && authority.SafeWorkspaceReadDiagnostic(classified.Stage, classified.Reason) {
		out.Stage, out.Reason = classified.Stage, classified.Reason
	}
	return out
}
