package conversation

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// View is what the owner is told about the conversation.
type View string

const (
	ViewNew         View = "new"
	ViewNotObserved View = "not_observed"
	ViewRetained    View = "retained"
	ViewReview      View = "review_required"
	ViewUnavailable View = "unavailable"
)

// Refusal is why a new task is not admitted over the conversation; empty admits.
type Refusal string

const (
	Admitted       Refusal = ""
	TaskInProgress Refusal = "CHATGPT_TASK_IN_PROGRESS"
	StateFailed    Refusal = "CHATGPT_CONVERSATION_STATE_FAILED"
	ReviewRequired Refusal = "CHATGPT_CONVERSATION_REVIEW_REQUIRED"
)

// Outcome is how a task ended, as far as the retention of its conversation asks.
type Outcome string

const (
	Completed          Outcome = "completed"
	NotAuthenticated   Outcome = "not_authenticated"
	FailedBeforeSubmit Outcome = "failed_before_submit"
	OutcomeUnknown     Outcome = "outcome_unknown"
)

// Saved is what a running profile knows of its conversation record. The zero
// value knows nothing and writes nothing: it is the state after the record could
// not be read or saved, and it lasts until the next start, so a failed save is
// never repeated.
type Saved struct {
	Available bool
	Record    *Record
}

// Recover is what a start publishes for the record it read. It changes nothing
// on disk. A retained record whose address is not canonical is not used: the
// profile knows nothing of it and starts at its home.
func Recover(record *Record, fixtureOrigin string) Saved {
	if record != nil && record.State == RecordRetained && !Canonical(record.Address, fixtureOrigin) {
		return Saved{}
	}
	return Saved{
		Available: true,
		Record:    record,
	}
}

// Missed reports a possibly sent operation for which the saved address is
// no longer evidence. It must be recorded as unresolved before admission.
func (s Saved) Missed(held operation.Record, found bool) bool {
	return operation.Unsettled(held, found) && (s.Record == nil || s.Record.OperationID != held.ID)
}

// Address is the retained address a start opens, or empty for the home page.
func (s Saved) Address() string {
	if s.State() != ViewRetained {
		return ""
	}
	return s.Record.Address
}

// State is the view of the conversation itself.
func (s Saved) State() View {
	switch {
	case !s.Available:
		return ViewUnavailable
	case s.Record != nil && s.Record.State == RecordRetained:
		return ViewRetained
	case s.Record != nil && s.Record.State == RecordUnresolved:
		return ViewReview
	}
	return ViewNew
}

// Continuity is State as the evidence of a task names it.
func (s Saved) Continuity() View {
	if state := s.State(); state != ViewNew {
		return state
	}
	return ViewNotObserved
}

// Refusal answers a new task. busy says that another conversation is running or
// starting, which is answered before anything about the record.
func (s Saved) Refusal(busy bool) Refusal {
	switch {
	case busy:
		return TaskInProgress
	case !s.Available:
		return StateFailed
	case s.State() == ViewReview:
		return ReviewRequired
	}
	return Admitted
}

// Retention is what a finished task leaves to do.
type Retention struct {
	// Write is set when a record is to be saved: with the observed address, or,
	// when that is nil, unresolved.
	Write   bool
	Address *string
	// Answer is what the task reports: after the write succeeded, or at once
	// when there is none. A write that did not succeed, refused or unproven,
	// leaves the zero Saved and answers ViewUnavailable.
	Answer View
}

// Retention decides what to keep of a finished task. routed says that the page
// that ran it is still there; address is what that page gave. A task that never
// reached the account changes nothing. Every other outcome, an unknown one
// included, is saved: the conversation may exist.
func (s Saved) Retention(outcome Outcome, routed bool, address *string) Retention {
	if outcome == NotAuthenticated || outcome == FailedBeforeSubmit {
		return Retention{Answer: s.Continuity()}
	}
	if !s.Available || !routed {
		return Retention{Answer: ViewUnavailable}
	}
	if address == nil {
		return Retention{
			Write:  true,
			Answer: ViewReview,
		}
	}
	return Retention{
		Write:   true,
		Address: address,
		Answer:  ViewRetained,
	}
}

// NewProfileRecord checks the exact observed address before any storage normalization.
// A profile must be able to open the link it saves on its next start.
func NewProfileRecord(operationID string, address *string, at time.Time, fixtureOrigin string) (Record, bool) {
	if address != nil && !Canonical(*address, fixtureOrigin) {
		return Record{}, false
	}
	return NewRecord(operationID, address, at)
}

// Shown is what the page of a finished task shows of its conversation: whether
// it is still there and the address it gave, nil for none.
type Shown struct {
	Routed  bool
	Address *string
}

// Known is what is known of the saved conversation after a change.
type Known struct {
	State      View
	Continuity View
	Refusal    Refusal
}
