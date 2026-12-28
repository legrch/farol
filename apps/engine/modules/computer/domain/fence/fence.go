// Package fence holds the states of the Computer execution fence and what each
// of them allows. The files are under the launch root the desktop and every
// Computer MCP process share; an older and a newer version read the same ones,
// so no name here may change.
package fence

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"unicode/utf16"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

const (
	// Directory holds the records, the shell markers and the admission lock.
	Directory = "execution-fence"
	// Mutation is the directory that excludes a second fence raise. A holder
	// that dies leaves it there: it is never taken by age or by a guess.
	Mutation = "execution-fence-mutation.lock"
	// Admission is the lock file. It is never removed: a later holder would
	// lock another file while an older one still holds this one.
	Admission = "admission.lock"

	Kind = "summary_only_phase"
	// Limit is the largest record that is read.
	Limit = 4 * 1024
)

var (
	ErrRoot    = failure.New(failure.Refused, "EXECUTION_FENCE_ROOT_NOT_ABSOLUTE")
	ErrUnsafe  = failure.New(failure.Refused, "COMPUTER_EXECUTION_FENCE_ROOT_UNSAFE")
	ErrLock    = failure.New(failure.Refused, "EXECUTION_FENCE_LOCK_UNSAFE")
	ErrSupport = failure.New(failure.Refused, "EXECUTION_FENCE_LOCK_UNSUPPORTED")
	ErrBusy    = failure.New(failure.Refused, "EXECUTION_FENCE_ACTIVE_COMPUTER_WORK")
	ErrHeld    = failure.New(failure.Refused, "EXECUTION_FENCE_MUTATION_HELD")
	ErrShell   = failure.New(failure.Refused, "EXECUTION_FENCE_UNVERIFIED_SHELL")
	ErrShellID = failure.New(failure.Refused, "EXECUTION_FENCE_SHELL_ID_INVALID")
	ErrOwner   = failure.New(failure.Refused, "EXECUTION_FENCE_SHELL_NOT_OWNED")
	ErrRecord  = failure.New(failure.Refused, "EXECUTION_FENCE_RECORD_INVALID")
	ErrActive  = failure.New(failure.Refused, "COMPUTER_SUMMARY_PHASE_ACTIVE")
	ErrUnread  = failure.New(failure.Refused, "COMPUTER_EXECUTION_FENCE_UNREADABLE")
	// ErrDraining ends a call that only reads, for an update's drain.
	ErrDraining = failure.New(failure.Refused, "COMPUTER_UPDATE_DRAIN_ACTIVE")
	// ErrUnsettled refuses a drain over a mutation of an earlier release whose
	// outcome is not known. The owner is told the code as it stands.
	ErrUnsettled = failure.New(failure.Refused, "UPDATE_WORK_PENDING")
	// ErrRecords: the mutations of an earlier release cannot be read, which says
	// nothing about them.
	ErrRecords = failure.New(failure.Unavailable, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	// ErrRelease: an admission could not be given up, whether its effect ran or
	// was refused.
	ErrRelease   = failure.New(failure.Unknown, "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED")
	codeFiles    = "EXECUTION_FENCE_UNAVAILABLE"
	codeDoubtful = "EXECUTION_FENCE_UNCONFIRMED"
)

// Refused classifies a failure before anything that fences or unfences was
// written.
// A failure that is already classified keeps its classification.
func Refused(err error) error {
	var known *failure.Error
	if err == nil || errors.As(err, &known) {
		return err
	}
	return failure.Wrap(failure.Refused, codeFiles, err)
}

// Doubtful classifies a failure after a change may have reached the disk. A
// raise that answers this counts as raised, a lowering as not done.
// It keeps the code that says what went wrong.
func Doubtful(err error) error {
	if err == nil {
		return nil
	}
	code := codeDoubtful
	var known *failure.Error
	if errors.As(err, &known) {
		code = known.Code()
	}
	return failure.Wrap(failure.Unknown, code, err)
}

// Operation names one summary-only phase of one task.
type Operation struct{ ID, Task string }

// Record is one raised phase.
type Record struct {
	Operation
	RaisedAt string
}

// Valid bounds the identities as the reader of the file does, in UTF-16 units.
func (r Record) Valid() bool {
	return within(r.ID, 160) && within(r.Task, 160) && within(r.RaisedAt, 64)
}

func within(s string, limit int) bool {
	units := len(utf16.Encode([]rune(s)))
	return units >= 1 && units <= limit
}

var (
	record  = regexp.MustCompile(`^[a-f0-9]{64}\.json$`)
	marker  = regexp.MustCompile(`^shell-[a-f0-9]{64}\.json$`)
	history = regexp.MustCompile(`^unresolved-shell-[a-f0-9]{64}\.json$`)
	shellID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,160}$`)
)

// Name is the record file of an operation.
func Name(operation string) string {
	digest := sha256.Sum256([]byte(operation))
	return hex.EncodeToString(digest[:]) + ".json"
}

// Shell is the marker file of a shell command.
func Shell(operation string) string { return "shell-" + Name(operation) }

// History is the name a marker is preserved under.
func History(marker string) string { return "unresolved-" + marker }

// Reservable reports whether a shell command may be marked under this name.
func Reservable(operation string) bool { return shellID.MatchString(operation) }

// Recorded reports whether an entry is a record.
func Recorded(name string) bool { return record.MatchString(name) }

// Marked reports whether an entry is a shell marker.
func Marked(name string) bool { return marker.MatchString(name) }

// Preserved reports whether an entry is preserved shell history. It fences
// nothing and is never removed.
func Preserved(name string) bool { return history.MatchString(name) }
