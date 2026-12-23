// Package operation holds the rules of the ledger of one-shot ChatGPT
// operations: what a record may say, which step may follow which, what a
// restart makes of each phase and what an update must wait for. They are those
// of the TypeScript journal (src/apps/desktop/chatgpt/journal.ts and
// record.ts), which still decides every operation of the product.
//
// It is not domain/journal, the content-free lifecycle journal of the turns
// Chat runs itself, nor domain/turn: an operation here has one Send, no queue,
// slot or generation, and outlives the process.
package operation

import (
	"strings"
	"time"

	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// The refusals of the rules. Each is decided before anything is written.
var (
	ErrActive     = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_ACTIVE")
	ErrConflict   = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_CONFLICT")
	ErrTransition = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_TRANSITION")
	ErrNotFound   = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_NOT_FOUND")
	// ErrValue: a value that no record can hold. The TypeScript writer refuses
	// it in its schema, without a code of its own.
	ErrValue = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_FAILED")
)

// Phase is how far an operation has come. It only moves forward.
type Phase string

const (
	// Prepared: a preview exists and nothing was sent.
	Prepared Phase = "prepared"
	// Intended: from here on a Send may have happened.
	Intended Phase = "dispatch_intent"
	// Retained: the result is kept until its delivery is acknowledged.
	Retained Phase = "result_retained"
	// Acknowledged: nothing is left to do.
	Acknowledged Phase = "delivery_acknowledged"
)

// Kind is what an operation hands to ChatGPT.
type Kind string

const (
	Readonly   Kind = "readonly"
	Attachment Kind = "attachment"
)

// State is how an operation ended.
type State string

const (
	Completed          State = "completed"
	SendRequested      State = "send_requested"
	NotAuthenticated   State = "not_authenticated"
	FailedBeforeSubmit State = "failed_before_submit"
	OutcomeUnknown     State = "outcome_unknown"
)

// Cleanup is what became of the staged attachments.
type Cleanup string

const (
	NoCleanup      Cleanup = ""
	Removed        Cleanup = "removed"
	PendingCleanup Cleanup = "pending_startup_cleanup"
)

const (
	// Interrupted is the code of the unknown result that a restart makes of an
	// intent without one.
	Interrupted = "CHATGPT_TASK_INTERRUPTED_AFTER_INTENT"

	// MaxInteger is the largest integer a JavaScript reader reads exactly.
	MaxInteger     = 1<<53 - 1
	maxCode        = 120
	maxAttachments = 4
	maxBytes       = 20 << 20
)

// Result is the content-free outcome of an operation. An empty Code is none.
type Result struct {
	State       State
	Code        string
	Deltas      int64
	Characters  int64
	Attachments int64
	Bytes       int64
	Cleanup     Cleanup
}

// Valid reports that a record can hold the result.
func (r Result) Valid() bool {
	switch r.State {
	case Completed, SendRequested, NotAuthenticated, FailedBeforeSubmit, OutcomeUnknown:
	default:
		return false
	}
	switch r.Cleanup {
	case NoCleanup, Removed, PendingCleanup:
	default:
		return false
	}
	return (r.Code == "" || code(r.Code)) && counted(r.Deltas, MaxInteger) && counted(r.Characters, MaxInteger) &&
		counted(r.Attachments, maxAttachments) && counted(r.Bytes, maxBytes)
}

func counted(n, maximum int64) bool { return n >= 0 && n <= maximum }

func code(value string) bool {
	return len(value) <= maxCode && value[0] >= 'A' && value[0] <= 'Z' &&
		strings.Trim(value, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") == ""
}

// Record is what one journal holds. The phase and the result are independent in
// the stored schema, so HasResult says whether there is one.
type Record struct {
	ID               string
	Kind             Kind
	Phase            Phase
	Created, Updated time.Time
	Result           Result
	HasResult        bool
}

// Valid reports that a journal can hold the record. The times are judged where
// they are spelled.
func (r Record) Valid() bool {
	switch r.Phase {
	case Prepared, Intended, Retained, Acknowledged:
	default:
		return false
	}
	if r.Kind != Readonly && r.Kind != Attachment {
		return false
	}
	if r.HasResult && !r.Result.Valid() || !r.HasResult && r.Result != (Result{}) {
		return false
	}
	return Identifier(r.ID)
}

// Identifier reports that id names an operation: a UUID of version 4 in lower
// case.
func Identifier(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		case 14:
			if c != '4' {
				return false
			}
		case 19:
			if strings.IndexByte("89ab", c) < 0 {
				return false
			}
		default:
			if strings.IndexByte("0123456789abcdef", c) < 0 {
				return false
			}
		}
	}
	return true
}

// Journal names one file of the ledger: the shared one, which holds the current
// operation of the chat window, or that of one deep-test attempt.
type Journal struct{ Attempt string }

// Deep reports that the journal is that of a deep-test attempt.
func (j Journal) Deep() bool { return j.Attempt != "" }

// Valid reports that the journal can be named.
func (j Journal) Valid() bool { return !j.Deep() || Identifier(j.Attempt) }

// Holds reports that a record of this operation belongs in the journal: an
// attempt has only its own, and it is read-only.
func (j Journal) Holds(id string, kind Kind) bool {
	return !j.Deep() || id == j.Attempt && kind == Readonly
}
