package workspace

import (
	"context"
	"strconv"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

// VerifyQuery is the one inspection of a connector verification: the subtree
// of one workspace, or the explicitly empty catalogue, for one execution.
type VerifyQuery struct{ port.VerificationInspection }

// VerifyResult is what the inspection answered for exactly that request.
type VerifyResult struct{ port.VerificationInspected }

// Verify runs the one inspection of a connector verification on the Service
// NewForExecution built over the verification's lease, and refuses an answer
// to another request: a proof must never name a call, workspace or execution
// that was not inspected.
func (s *Service) Verify(ctx context.Context, q VerifyQuery) (*VerifyResult, error) {
	e := q.Execution
	epoch, epochErr := strconv.ParseUint(e.TaskEpoch, 10, 64)
	generation, generationErr := strconv.ParseUint(e.Generation, 10, 64)
	if epochErr != nil || generationErr != nil || s.selected == nil || e.TurnID != s.selected.TurnID {
		return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	if q.Catalogue {
		in := CatalogueRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch,
			ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: q.CallID}
		out, err := s.Catalogue(ctx, in)
		if err != nil {
			return nil, err
		}
		if out == nil {
			return nil, nativeFailure(nil)
		}
		if !emptyCatalogueOf(in, out) {
			return nil, unproved()
		}
		return &VerifyResult{port.VerificationInspected{CallID: out.CallID}}, nil
	}
	in := ContextRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch,
		ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: q.CallID, WorkspaceID: q.WorkspaceID, RelativePath: "."}
	out, err := s.Inspect(ctx, in)
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, nativeFailure(nil)
	}
	if !subtreeOf(in, out) {
		return nil, unproved()
	}
	return &VerifyResult{port.VerificationInspected{WorkspaceID: out.WorkspaceID, CallID: out.CallID}}, nil
}

// emptyCatalogueOf reports that out answers exactly in and lists, explicitly,
// no workspace: a catalogue proof claims no file access.
func emptyCatalogueOf(in CatalogueRequest, out *CatalogueResponse) bool {
	return out.OwnerID == in.OwnerID && out.SessionID == in.SessionID && out.TaskID == in.TaskID && out.TaskEpoch == in.TaskEpoch &&
		out.ParticipantID == in.ParticipantID && out.TurnID == in.TurnID && out.Generation == in.Generation && out.CallID == in.CallID &&
		out.Workspaces != nil && len(out.Workspaces) == 0
}

// subtreeOf reports that out answers exactly in with the whole subtree.
func subtreeOf(in ContextRequest, out *ContextResponse) bool {
	return out.OwnerID == in.OwnerID && out.SessionID == in.SessionID && out.TaskID == in.TaskID && out.TaskEpoch == in.TaskEpoch &&
		out.ParticipantID == in.ParticipantID && out.TurnID == in.TurnID && out.Generation == in.Generation && out.CallID == in.CallID &&
		out.WorkspaceID == in.WorkspaceID && out.RelativePath == "." && out.Scope == "subtree"
}

func unproved() error {
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}
