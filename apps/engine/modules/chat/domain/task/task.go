// Package task holds the rules of a prepared ChatGPT task: what the owner has
// been shown a preview of and may still send. It says whether one may be
// prepared, whether the held one is still the one the owner saw, and what a
// selected file may be.
package task

import (
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Lifetime is how long a prepared task may be sent.
const Lifetime = 10 * time.Minute

// Task is one prepared task. It lives in memory only: a restart forgets it, and
// nothing was sent.
type Task struct {
	question turn.Question
	kind     operation.Kind
	origin   Origin
	// Only detached copies of the manifest leave the task.
	files []File
	until time.Time
}

// Origin is the folder a read-only task was read from, and the verification and the Computer settings its preview was made under.
type Origin struct{ Workspace, Account, Generation string }

// New binds a preview to the owner before any private files are staged.
func New(id string, kind operation.Kind) (Task, error) {
	q, err := turn.Prepare(turn.Human(id))
	if err != nil || kind != operation.Readonly && kind != operation.Attachment {
		return Task{}, domain.ErrOperationValue
	}
	return Task{question: q, kind: kind}, nil
}

func (t Task) Kind() operation.Kind { return t.kind }
func (t Task) Origin() Origin       { return t.origin }
func (t Task) Until() time.Time     { return t.until }

// ReadFrom records what the preview is read from.
func (t Task) ReadFrom(origin Origin) Task {
	t.origin = origin
	return t
}

func (t Task) ID() string {
	return t.question.OperationID()
}

func (t Task) Sent() bool {
	return t.question.Sent()
}

// Preview fixes the copies and the lifetime when staging finishes.
func (t Task) Preview(files []File, at time.Time) Task {
	t.files = slices.Clone(files)
	t.until = at.Add(Lifetime)
	return t
}

func (t Task) Files() []File {
	return slices.Clone(t.files)
}

// Dispatch is a candidate until the ledger grants the one send.
func (t Task) Dispatch(id string) (Task, error) {
	if t.kind != operation.Attachment || t.until.IsZero() || len(t.files) == 0 {
		return t, domain.ErrOperationTransition
	}
	next, err := t.question.Dispatch(turn.Human(id))
	if err != nil {
		return t, err
	}
	t.question = next
	return t, nil
}

// Answer counts only the files of the granted send.
func (t Task) Answer(result operation.Result, removed bool) operation.Result {
	result.Attachments, result.Bytes = int64(len(t.files)), 0
	for _, file := range t.files {
		result.Bytes += file.Bytes
	}
	result.Cleanup = operation.PendingCleanup
	if removed {
		result.Cleanup = operation.Removed
	}
	return result
}

// Expired reports that the task can no longer be sent: its time has passed on
// the monotonic clock or on the wall clock.
func (t Task) Expired(at time.Time) bool {
	return passed(t.until.Sub(at), t.until.Round(0).Sub(at.Round(0)))
}

// passed judges what is left on each clock. The monotonic one stands still while
// the machine sleeps, so it alone would let a preview of noon be sent in the
// evening; the wall one can be set back, so it alone would let one be sent for
// ever.
func passed(monotonic, wall time.Duration) bool {
	return monotonic <= 0 || wall <= 0
}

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
