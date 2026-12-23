package connector

import "slices"

// Launch is what the desktop knows about the run that is starting.
type Launch struct {
	Environment      string `json:"environment"`
	BuildEnvironment string `json:"buildEnvironment"`
	PreviousRunClean bool   `json:"previousRunClean"`
}

// Restorable is one saved document as a resume reads it.
type Restorable struct {
	Settings Settings `json:"settings"`
	// TaskRoute: a Codex task route is selected.
	TaskRoute bool `json:"taskRoute"`
	// PendingEdit: a workspace edit is not yet delivered.
	PendingEdit       bool         `json:"pendingEdit"`
	ComputerReachable Reachability `json:"computerReachable"`
	ComputerUnknown   bool         `json:"computerUnknown"`
}

// ShouldResume admits one resume of a Computer-only route that was ready, or
// drained for an update, when a clean run of the same build identity ended. An
// explicit Stop clears the saved runtime; unknown state and a task route need
// their own deliberate start.
func ShouldResume(launch Launch, saved Restorable) bool {
	settings := saved.Settings
	connector, computer := settings.Connector, settings.Computer
	runtime := connector.Runtime
	if launch.Environment != launch.BuildEnvironment || !launch.PreviousRunClean ||
		saved.TaskRoute || saved.PendingEdit || !connector.Configured() ||
		runtime == nil || !resumable(settings) ||
		runtime.ConnectorGeneration != connector.Generation ||
		runtime.ComputerGeneration != computer.Generation ||
		settings.Uncertain() || saved.ComputerUnknown {
		return false
	}
	if len(computer.Workspaces) == 0 {
		return true
	}
	verified := computer.Verification
	return saved.ComputerReachable == Reachable && verified != nil &&
		verified.ConfigRevision == computer.Generation && verified.WorkspaceID != nil &&
		slices.ContainsFunc(computer.Workspaces, func(w Workspace) bool {
			return w.RootIdentity != nil && w.WorkspaceID == *verified.WorkspaceID
		})
}

func resumable(settings Settings) bool {
	switch settings.Connector.Runtime.State {
	case RuntimeReady:
		return true
	case RuntimeUnreachable:
		return drained(settings)
	}
	return false
}

func drained(settings Settings) bool {
	reason := settings.Connect.Unavailable
	return reason != nil && *reason == drainedForUpdate
}

// RenewalOrder lists the folders to check again before a resume under a new
// build: every bound folder, the selected one last, because a stale secondary
// folder would prevent the shared Shell scope. The list is empty when nothing
// needs checking; the second value is false when the resume must be skipped.
func RenewalOrder(settings Settings, buildID string) ([]string, bool) {
	computer := settings.Computer
	verified := computer.Verification
	if len(computer.Workspaces) == 0 || verified != nil && verified.BuildID == buildID {
		return []string{}, true
	}
	if verified == nil || verified.WorkspaceID == nil {
		return nil, false
	}
	order := []string{}
	for _, workspace := range computer.Workspaces {
		if workspace.RootIdentity != nil && workspace.WorkspaceID != *verified.WorkspaceID {
			order = append(order, workspace.WorkspaceID)
		}
	}
	return append(order, *verified.WorkspaceID), true
}
