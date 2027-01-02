package delivery

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

const Backend = "go-owner-v2"

// PendingOf is the undelivered edit of the document, false without one.
func PendingOf(current *document.Object) (Pending, bool) {
	if current == nil {
		return Pending{}, false
	}
	held := current.At("computer.pendingEdit")
	if held == nil {
		return Pending{}, false
	}
	return Pending{
		Backend:            held.Text("backend"),
		OperationID:        held.Text("operationId"),
		ProfileID:          held.Text("profileId"),
		WorkspaceID:        held.Text("workspaceId"),
		RelativePath:       held.Text("relativePath"),
		BeforeSHA256:       held.Text("beforeSha256"),
		SubmittedAt:        held.Text("submittedAt"),
		ComputerGeneration: held.Count("computerGeneration"),
	}, true
}
