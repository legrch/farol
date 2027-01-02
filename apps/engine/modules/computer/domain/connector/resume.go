package connector

import (
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Launch is what the desktop knows about the run that is starting.
type Launch struct {
	Environment      string `json:"environment"`
	BuildEnvironment string `json:"buildEnvironment"`
	PreviousRunClean bool   `json:"previousRunClean"`
	// Successor: this core takes the place of one that was lost in this run of
	// the app, and whose end was seen.
	Successor bool `json:"successor"`
	// Checked is set once the folder of an unknown file outcome has passed its
	// check in this resume.
	Checked *Checked `json:"checked"`
}

// Checked is what that check leaves to the resume.
type Checked struct {
	// Restore: a running connector was stopped for the check, so this session
	// owes it back even where the previous run did not end cleanly.
	Restore bool `json:"restore"`
}

// Restorable is one saved document as a resume reads it.
type Restorable struct {
	Settings Settings `json:"settings"`
	// TaskRoute: a Codex task route is selected.
	TaskRoute bool `json:"taskRoute"`
	// PendingEdit: a workspace edit is not yet delivered.
	PendingEdit       bool                  `json:"pendingEdit"`
	ComputerReachable snapshot.Reachability `json:"computerReachable"`
	ComputerUnknown   bool                  `json:"computerUnknown"`
}

// ShouldResume admits one resume of a Computer-only route that was ready, or
// drained by Farol, when a clean run of the same build identity ended, or for
// the successor of a lost core. An explicit Stop clears the saved runtime;
// unknown state and a task route need their own deliberate start.
func ShouldResume(launch Launch, saved Restorable) bool {
	clean := launch.PreviousRunClean || launch.Successor || launch.Checked != nil && launch.Checked.Restore
	if launch.Environment != launch.BuildEnvironment || !clean ||
		!Resumable(saved) || saved.ComputerUnknown {
		return false
	}
	computer := saved.Settings.Computer
	if len(computer.Workspaces) == 0 {
		return true
	}
	verified := computer.Verification
	return saved.ComputerReachable == snapshot.Reachable && verified != nil &&
		verified.ConfigRevision == computer.Generation && verified.WorkspaceID != nil &&
		slices.ContainsFunc(computer.Workspaces, func(w Workspace) bool {
			return w.RootIdentity != nil && w.WorkspaceID == *verified.WorkspaceID
		})
}

// Resumable is the connector's half of that: the saved connection could be
// given back, whatever the folders say. It is asked before Farol stops a running
// connector for work of its own.
func Resumable(saved Restorable) bool {
	settings := saved.Settings
	connector := settings.Connector
	runtime := connector.Runtime
	return !saved.TaskRoute && !saved.PendingEdit && connector.Configured() &&
		runtime != nil && held(settings) &&
		runtime.ConnectorGeneration == connector.Generation &&
		runtime.ComputerGeneration == settings.Computer.Generation &&
		!settings.Uncertain()
}

// held reports a saved runtime that was running, or that Farol drained.
func held(settings Settings) bool {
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
	return reason != nil && *reason == drainedForVerification
}

// Plan answers whether this run resumes the saved connection, and which folders
// are checked again before the start, in order.
func Plan(launch Launch, saved Restorable, buildID string) ([]string, bool) {
	if !ShouldResume(launch, saved) {
		return nil, false
	}
	return RenewalOrder(saved.Settings, buildID, launch.Checked != nil)
}

// RenewalOrder lists the folders to check again before a resume under a new
// build: every bound folder, the selected one last, because a stale secondary
// folder would prevent the shared Shell scope. The list is empty when nothing
// needs checking; the second value is false when the resume must be skipped.
// After the selected folder's own check (checked), only the other bound folders
// whose check is of another build remain.
func RenewalOrder(settings Settings, buildID string, checked bool) ([]string, bool) {
	computer := settings.Computer
	verified := computer.Verification
	if len(computer.Workspaces) == 0 || !checked && verified != nil && verified.BuildID == buildID {
		return []string{}, true
	}
	if verified == nil || verified.WorkspaceID == nil {
		return nil, false
	}
	order := []string{}
	for _, workspace := range computer.Workspaces {
		if workspace.RootIdentity == nil || workspace.WorkspaceID == *verified.WorkspaceID ||
			checked && (workspace.AccessCheck == nil || workspace.AccessCheck.BuildID == buildID) {
			continue
		}
		order = append(order, workspace.WorkspaceID)
	}
	if !checked {
		order = append(order, *verified.WorkspaceID)
	}
	return order, true
}

// FolderCheck is what the window says about an unknown file mark.
type FolderCheck string

const (
	CheckingFolder  FolderCheck = "checking"
	WaitingFolder   FolderCheck = "waiting"
	FailedFolder    FolderCheck = "failed"
	StopUnconfirmed FolderCheck = "stop-unconfirmed"
)

// ReverifyDelay is the wait before Farol looks at a file mark again.
const ReverifyDelay = 30 * time.Second

const (
	attemptsPerMark = 2
	// Checks that lost only to another write of the settings cost no attempt.
	freeMoves = 3
	// movedCode is the folder check's refusal of a document that moved on.
	movedCode = "AUTHORITY_CHANGE_IN_PROGRESS"
)

// Reverify is what Farol has done about one unknown file mark.
type Reverify struct {
	Attempts int
	Moved    int
	// Folder is the folder of the write, kept while its undelivered record names
	// it.
	Folder string
	Check  FolderCheck
	// Restore: a running connector was stopped for this check, so this session
	// owes it back even where the previous one did not end cleanly.
	Restore bool
}

// Over reports that nothing more is tried for this mark: its checks failed, or
// a stop whose end is unknown stands before them.
func (r Reverify) Over() bool {
	return r.Check == FailedFolder || r.Check == StopUnconfirmed
}

// Spent reports that the folder check is not sent again.
func (r Reverify) Spent() bool {
	return r.Attempts >= attemptsPerMark
}

// Spend ends the attempts, whatever is left of them.
func (r *Reverify) Spend() {
	r.Attempts = attemptsPerMark
}

// Failed counts one failed check. One that another write of the settings beat,
// as its refusal and the moved revision say, costs nothing a few times.
func (r *Reverify) Failed(code string, moved bool) {
	if code == movedCode && moved && r.Moved < freeMoves {
		r.Moved++
		return
	}
	r.Attempts++
}
