package journal

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

// StopRequest is captured before the first Stop. Effect identities are distinct
// from the parent and from RPC request IDs. Child fields are all absent for an
// ordinary non-migration command; a migration fixes all of them before Stop.
type StopRequest struct {
	OperationID         string `json:"operationId"`
	RequestDigest       string `json:"requestDigest"`
	CommandKind         string `json:"commandKind"`
	CommandDigest       string `json:"commandDigest"`
	Purpose             string `json:"purpose"`
	ProfileID           string `json:"profileId"`
	OwnerID             string `json:"ownerId"`
	ComputerID          string `json:"computerId"`
	WorkspaceID         string `json:"workspaceId"`
	Root                string `json:"root"`
	ConsentDigest       string `json:"consentDigest"`
	ExpectedRevision    string `json:"expectedRevision"`
	ComputerGeneration  string `json:"computerGeneration"`
	ConnectorGeneration string `json:"connectorGeneration"`
	SettingsDigest      string `json:"settingsDigest"`
	BootUUID            string `json:"bootUuid"`
	HostLifetimeID      string `json:"hostLifetimeId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeID           string `json:"runtimeId"`
	BuildID             string `json:"buildId"`
	StopEffectID        string `json:"stopEffectId"`
	SettingsEffectID    string `json:"settingsEffectId"`
	CleanupEffectID     string `json:"cleanupEffectId"`
	ChildOperationID    string `json:"childOperationId,omitempty"`
	ChildMode           string `json:"childMode,omitempty"`
	ChildIntentDigest   string `json:"childIntentDigest,omitempty"`
}

func ValidStopRequest(r StopRequest) bool {
	if !uuid.MatchString(r.OperationID) || !digest.Valid(r.RequestDigest) || !digest.Valid(r.CommandDigest) ||
		!digest.Valid(r.ConsentDigest) || !digest.Valid(r.SettingsDigest) || !digest.Valid(r.BuildID) ||
		!identity.MatchString(r.ProfileID) || !identity.MatchString(r.OwnerID) || !identity.MatchString(r.ComputerID) ||
		!identity.MatchString(r.HostLifetimeID) || !identity.MatchString(r.BackendGeneration) || !identity.MatchString(r.RuntimeID) ||
		!uuid.MatchString(r.BootUUID) || !stopDecimal(r.ExpectedRevision, false) || !stopDecimal(r.ComputerGeneration, false) || !stopDecimal(r.ConnectorGeneration, false) {
		return false
	}
	var purpose string
	switch r.CommandKind {
	case "computer.add-workspace", "computer.update-access", "computer.update-commands", "computer.update-file-policy", "computer.remove-workspace", "computer.confirm-workspace", "computer.rebind-workspace":
		purpose = "workspace-change"
	case "connector.stop":
		purpose = "owner-stop"
	case "connector.repair":
		purpose = "repair"
	case "update":
		purpose = "update"
	case "quit":
		purpose = "quit"
	default:
		return false
	}
	if r.Purpose != purpose {
		return false
	}
	if (r.WorkspaceID == "") != (r.Root == "") {
		return false
	}
	// An add/global-policy change cannot invent a selected existing root;
	// a workspace-specific command cannot omit its original fixed root.
	switch r.CommandKind {
	case "computer.add-workspace", "computer.update-commands", "computer.update-file-policy":
		if r.WorkspaceID != "" {
			return false
		}
	case "computer.update-access", "computer.remove-workspace", "computer.confirm-workspace", "computer.rebind-workspace":
		if r.WorkspaceID == "" {
			return false
		}
	}
	if r.WorkspaceID != "" && (!identity.MatchString(r.WorkspaceID) || !validStopRoot(r.Root)) {
		return false
	}
	ids := map[string]bool{r.OperationID: true}
	for _, id := range []string{r.StopEffectID, r.SettingsEffectID, r.CleanupEffectID} {
		if !uuid.MatchString(id) || ids[id] {
			return false
		}
		ids[id] = true
	}
	childMode := ""
	switch r.CommandKind {
	case "computer.confirm-workspace":
		childMode = "legacy-confirm"
	case "computer.rebind-workspace":
		childMode = "enrolled-rebind"
	}
	if r.ChildOperationID == "" {
		return childMode == "" && r.ChildMode == "" && r.ChildIntentDigest == ""
	}
	return r.Purpose == "workspace-change" && r.WorkspaceID != "" && uuid.MatchString(r.ChildOperationID) && !ids[r.ChildOperationID] &&
		childMode != "" && r.ChildMode == childMode && digest.Valid(r.ChildIntentDigest)
}
