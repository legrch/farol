package delivery

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const Backend = "go-owner-v2"

// Stored is a pending edit as the record holds it; false for one of another
// journal.
func Stored(held *Pending) (*settings.Pending, bool) {
	if held == nil {
		return nil, true
	}
	return &settings.Pending{OperationID: held.OperationID, ProfileID: held.ProfileID, WorkspaceID: held.WorkspaceID,
		RelativePath: held.RelativePath, ComputerGeneration: held.ComputerGeneration, BeforeSHA256: held.BeforeSHA256,
		SubmittedAt: held.SubmittedAt}, held.Backend == Backend
}

func Loaded(slot settings.Slot) Snapshot {
	snapshot := Snapshot{Revision: slot.Revision, VerificationInvalidated: slot.Invalidated, Checked: slot.Checked,
		Current: Identity{ProfileID: slot.ProfileID, OwnerID: slot.OwnerID, ComputerID: slot.ComputerID, Generation: slot.Generation}}
	if held := slot.Pending; held != nil {
		snapshot.Pending = &Pending{Backend: Backend, OperationID: held.OperationID, ProfileID: held.ProfileID,
			WorkspaceID: held.WorkspaceID, RelativePath: held.RelativePath, ComputerGeneration: held.ComputerGeneration,
			BeforeSHA256: held.BeforeSHA256, SubmittedAt: held.SubmittedAt}
	}
	return snapshot
}

// PendingOf is the undelivered edit of the document, false without one.
func PendingOf(current *document.Object) (Pending, bool) {
	if current == nil {
		return Pending{}, false
	}
	held := current.At("computer.pendingEdit")
	if held == nil {
		return Pending{}, false
	}
	return Pending{Backend: held.Text("backend"), OperationID: held.Text("operationId"), ProfileID: held.Text("profileId"),
		WorkspaceID: held.Text("workspaceId"), RelativePath: held.Text("relativePath"), BeforeSHA256: held.Text("beforeSha256"),
		SubmittedAt: held.Text("submittedAt"), ComputerGeneration: held.Count("computerGeneration")}, true
}
