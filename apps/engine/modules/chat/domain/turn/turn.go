// Package turn owns content-free model request and delivery state.
// Its caller serializes transitions and persists intent before invoking a browser.
package turn

import (
	"math"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
)

type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Invalid     Code = "CHAT_INVALID"
	Conflict    Code = "CHAT_CONFLICT"
	Transition  Code = "CHAT_TRANSITION"
	Correlation Code = "CHAT_CORRELATION"
	Sequence    Code = "CHAT_SEQUENCE"
	NoDelta     Code = "CHAT_NO_DELTA"
	Unsettled   Code = "CHAT_UNSETTLED"
	Capacity    Code = "CHAT_CAPACITY"
	NotFound    Code = "CHAT_NOT_FOUND"
)

type Phase string

const (
	Admitted      Phase = "admitted"
	Pending       Phase = "pending"
	Running       Phase = "running"
	AwaitingOwner Phase = "awaiting-owner"
	ResultReady   Phase = "result-ready"
	Delivered     Phase = "delivered"
	Cancelled     Phase = "cancelled"
	Unknown       Phase = "unknown"
)

type Outcome string

const (
	Completed        Outcome = "completed"
	Refused          Outcome = "refused"
	Failed           Outcome = "failed"
	CancelledOutcome Outcome = "cancelled"
	UnknownOutcome   Outcome = "unknown"
)

// MaxComputerCalls bounds deduplication state without evicting used call IDs.
const MaxComputerCalls = 128

type Turn struct {
	question     Question
	digest       string
	phase        Phase
	reserved     bool
	reservation  Reservation
	bound        bool
	binding      Binding
	accepted     bool
	deltaCount   uint64
	lastSequence uint64
	hasResult    bool
	result       Result
	acknowledged bool
	settled      bool
	resume       Phase
	callID       string
	usedCallIDs  [MaxComputerCalls]string
	callCount    int
}

func New(identity Identity, digest string) (Turn, error) {
	question, err := Prepare(Run(identity))
	if err != nil || !hexdigest.Valid(digest) {
		return Turn{}, Invalid
	}
	return Turn{question: question, digest: digest, phase: Admitted}, nil
}

func (t *Turn) identity() Identity { return t.question.to.run }

func (t Turn) wait() (Turn, error) {
	if t.phase != Admitted {
		return t, Transition
	}
	t.phase = Pending
	return t, nil
}

func (t Turn) reserve(r Reservation) (Turn, error) {
	if t.phase != Pending || t.reserved {
		return t, Transition
	}
	if r.Identity != t.identity() || r.Ordinal < 1 || r.Ordinal > Slots || r.Generation == 0 || !opaque.Valid(r.BackendGeneration) {
		return t, Correlation
	}
	t.reserved, t.reservation = true, r
	return t, nil
}

func (t Turn) Bind(r Reservation, d Document) (Turn, error) {
	if !t.reserved || t.reservation != r {
		return t, Correlation
	}
	if t.phase != Pending || t.bound {
		return t, Transition
	}
	if !d.valid() {
		return t, Invalid
	}
	t.bound, t.binding = true, Binding{Reservation: r, Document: d}
	return t, nil
}

func (t Turn) matches(b Binding) bool {
	return t.bound && t.binding == b
}

// Dispatch records the one Send intent. Even a lost native reply cannot undo it.
func (t Turn) Dispatch(b Binding) (Turn, error) {
	if !t.matches(b) {
		return t, Correlation
	}
	if t.phase != Pending {
		return t, Transition
	}
	question, err := t.question.Dispatch(Run(b.Reservation.Identity))
	if err != nil {
		return t, err
	}
	t.phase, t.question = Running, question
	return t, nil
}

// AcceptConversation adopts the first real provider ID only on exact accepted Home evidence.
func (t Turn) AcceptConversation(b Binding, cid string) (Turn, error) {
	if !t.matches(b) || t.binding.Document.EffectiveProviderState() != ProviderHome || !opaque.Valid(cid) {
		return t, Correlation
	}
	if t.phase != Running || !t.question.Sent() || t.accepted {
		return t, Transition
	}
	t.binding.Document.ProviderState, t.binding.Document.ConversationID = ProviderBound, cid
	t.accepted = true
	return t, nil
}

func (t Turn) Accept(b Binding) (Turn, error) {
	if b.Document.EffectiveProviderState() != ProviderBound {
		return t, Correlation
	}
	if !t.matches(b) {
		return t, Correlation
	}
	if t.phase != Running || !t.question.Sent() || t.accepted {
		return t, Transition
	}
	t.accepted = true
	return t, nil
}

func (t Turn) AwaitOwner(b Binding) (Turn, error) {
	if !t.matches(b) {
		return t, Correlation
	}
	if t.phase != Pending && t.phase != Running {
		return t, Transition
	}
	t.resume, t.phase = t.phase, AwaitingOwner
	return t, nil
}

func (t Turn) Resume(b Binding) (Turn, error) {
	if !t.matches(b) {
		return t, Correlation
	}
	if t.phase != AwaitingOwner {
		return t, Transition
	}
	t.phase, t.resume = t.resume, ""
	return t, nil
}

func (t Turn) Delta(b Binding, sequence uint64) (Turn, error) {
	if !t.matches(b) {
		return t, Correlation
	}
	if t.phase != Running || !t.accepted || t.callID != "" {
		return t, Transition
	}
	if sequence <= t.lastSequence || t.deltaCount == math.MaxUint64 {
		return t, Sequence
	}
	t.lastSequence, t.deltaCount = sequence, t.deltaCount+1
	return t, nil
}

// RequestComputer pauses incremental output until the exact call is resolved.
// It does not execute a tool or submit its result to the provider.
func (t Turn) RequestComputer(b Binding, callID string) (Turn, error) {
	if !t.matches(b) {
		return t, Correlation
	}
	if t.phase != Running || !t.accepted || t.callID != "" {
		return t, Transition
	}
	if !opaque.Valid(callID) {
		return t, Invalid
	}
	for _, used := range t.usedCallIDs[:t.callCount] {
		if used == callID {
			return t, Conflict
		}
	}
	if t.callCount >= MaxComputerCalls {
		return t, Capacity
	}
	// The fixed array is copied with Turn. No old state shares a mutable map.
	t.usedCallIDs[t.callCount], t.callCount = callID, t.callCount+1
	t.callID = callID
	return t, nil
}

func (t Turn) ResolveComputer(b Binding, callID string) (Turn, error) {
	if !t.matches(b) || t.callID == "" || t.callID != callID {
		return t, Correlation
	}
	if t.phase != Running {
		return t, Transition
	}
	t.callID = ""
	return t, nil
}

func code(value string) bool {
	if len(value) < 1 || len(value) > 120 {
		return false
	}
	for n, ch := range value {
		if ch >= 'A' && ch <= 'Z' {
			continue
		}
		if n > 0 && ((ch >= '0' && ch <= '9') || ch == '_') {
			continue
		}
		return false
	}
	return true
}

// Cancel records local intent. After Send it cannot claim provider cancellation.
func (t Turn) Cancel(resultID string) (Turn, error) {
	if !t.identity().valid() {
		return t, Invalid
	}
	if t.hasResult {
		return t, Transition
	}
	if !opaque.Valid(resultID) {
		return t, Invalid
	}
	if t.question.Sent() {
		t.phase = Unknown
		t.result = Result{ID: resultID, Outcome: UnknownOutcome, Code: "CANCEL_AFTER_SEND"}
	} else {
		t.phase = Cancelled
		t.result = Result{ID: resultID, Outcome: CancelledOutcome, Code: "NOT_DISPATCHED"}
		// Reserved/prepared surfaces still require separate cleanup evidence.
		t.settled = !t.reserved
	}
	t.hasResult, t.callID = true, ""
	return t, nil
}
