package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// choice is the folder a file is being chosen in, as it was when the choice was
// asked for.
type choice struct {
	workspaceID, root string
	generation        uint64
}

// Preview is what the owner reviews before an edit.
type Preview struct {
	OperationID, WorkspaceID, RelativePath string
	Bytes                                  uint64
	BeforeSHA256, ExpiresAt                string
}

// busy reports an edit under way. It is called with mu held.
func (s *Service) busy(facts Facts) bool { return s.editing || facts.Editing }

// pending is the undelivered edit of the document, false without one.
func (s *Service) pending(ctx context.Context) (capability.FolderPending, bool) {
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return capability.FolderPending{}, false
	}
	held := current.At("computer.pendingEdit")
	if held == nil {
		return capability.FolderPending{}, false
	}
	return capability.FolderPending{Backend: held.Text("backend"), OperationID: held.Text("operationId"), ProfileID: held.Text("profileId"),
		WorkspaceID: held.Text("workspaceId"), RelativePath: held.Text("relativePath"), BeforeSHA256: held.Text("beforeSha256"),
		SubmittedAt: held.Text("submittedAt"), ComputerGeneration: held.Count("computerGeneration")}, true
}
