package connector

import "time"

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
	Attempts, Moved int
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
func (r Reverify) Over() bool { return r.Check == FailedFolder || r.Check == StopUnconfirmed }

// Spent reports that the folder check is not sent again.
func (r Reverify) Spent() bool { return r.Attempts >= attemptsPerMark }

// Spend ends the attempts, whatever is left of them.
func (r *Reverify) Spend() { r.Attempts = attemptsPerMark }

// Failed counts one failed check. One that another write of the settings beat,
// as its refusal and the moved revision say, costs nothing a few times.
func (r *Reverify) Failed(code string, moved bool) {
	if code == movedCode && moved && r.Moved < freeMoves {
		r.Moved++
		return
	}
	r.Attempts++
}
