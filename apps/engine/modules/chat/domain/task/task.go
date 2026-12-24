// Package task holds the rules of a prepared ChatGPT task: what the owner has
// been shown a preview of and may still send. It says whether one may be
// prepared, whether the held one is still the one the owner saw, and what a
// selected file may be.
package task

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Lifetime is how long a prepared task may be sent.
const Lifetime = 10 * time.Minute

// Task is one prepared task. It lives in memory only: a restart forgets it, and
// nothing was sent.
type Task struct {
	ID   string
	Kind operation.Kind
	// Workspace is the folder a read-only task was read from.
	Workspace string
	// Account and Generation are the verification and the Computer settings the
	// preview was made under.
	Account, Generation string
	// Files are the private copies of an attachment task.
	Files []File
	// Until is the moment the task ends, with the monotonic reading of the clock
	// that made it: see Expired.
	Until time.Time
	// Sent: the intent was granted, so the copies may be on their way and the
	// ledger's record is no longer a preview.
	Sent bool
}

// Expired reports that the task can no longer be sent: its time has passed on
// the monotonic clock or on the wall clock.
func (t Task) Expired(at time.Time) bool {
	return passed(t.Until.Sub(at), t.Until.Round(0).Sub(at.Round(0)))
}

// passed judges what is left on each clock. The monotonic one stands still while
// the machine sleeps, so it alone would let a preview of noon be sent in the
// evening; the wall one can be set back, so it alone would let one be sent for
// ever.
func passed(monotonic, wall time.Duration) bool { return monotonic <= 0 || wall <= 0 }

// Facts are what only the desktop knows when it asks: its build and what the
// saved settings say now. Settings is nil while they cannot be read.
type Facts struct {
	Build    string
	Settings *Settings
}

// Settings is what a task depends on of the saved settings.
type Settings struct {
	// ReviewRequired: the outcome of an earlier ChatGPT operation is unknown.
	ReviewRequired bool
	// Account identifies the whole verified ChatGPT record, and AccountBuild the
	// build that verified it. Both are empty without a verification.
	Account, AccountBuild string
	Generation            string
	// Verified names the workspace that the Computer verification is of, and
	// VerifiedGeneration the settings it was made under.
	Verified, VerifiedGeneration string
	Workspaces                   []Workspace
}

// Workspace is an added folder; Identified says that its identity was recorded.
type Workspace struct {
	ID         string
	Identified bool
}

func (s Settings) workspace(id string) (Workspace, bool) {
	for _, held := range s.Workspaces {
		if held.ID == id {
			return held, true
		}
	}
	return Workspace{}, false
}

// verified reports that the workspace is there and verified under these
// settings.
func (s Settings) verified(id string) bool {
	_, found := s.workspace(id)
	return found && s.Verified == id && s.VerifiedGeneration == s.Generation
}
