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

// Identity never contains a slot ordinal. Generation identifies the logical turn.
type Identity struct {
	ProfileID   string
	OwnerID     string
	SessionID   string
	TaskID      string
	TurnID      string
	OperationID string
	Generation  uint64
}

func (i Identity) sameTask(other Identity) bool {
	return i.OwnerID == other.OwnerID && i.SessionID == other.SessionID && i.TaskID == other.TaskID
}

func (i Identity) valid() bool {
	return opaque.Valid(i.ProfileID) && opaque.Valid(i.OwnerID) && opaque.Valid(i.SessionID) && opaque.Valid(i.TaskID) &&
		opaque.Valid(i.TurnID) && opaque.Valid(i.OperationID) && i.Generation > 0
}

// Reservation is a scheduler lease, not a durable task or native view identity.
type Reservation struct {
	Identity          Identity
	Ordinal           uint8
	Generation        uint64
	BackendGeneration string
}

// Document names the exact Desktop-owned surface and navigation observation.
// ConversationID is a validated opaque provider handle, never a caller URL.
type ProviderState string

const (
	ProviderHome  ProviderState = "home"
	ProviderBound ProviderState = "bound"
)

type Document struct {
	ProviderState      ProviderState
	ViewID             string
	ViewGeneration     uint64
	DocumentGeneration uint64
	ConversationID     string
}

// EffectiveProviderState preserves only legacy already-bound values. Home is never inferred.
func (d Document) EffectiveProviderState() ProviderState {
	if d.ProviderState == "" && opaque.Valid(d.ConversationID) {
		return ProviderBound
	}
	return d.ProviderState
}
func (d Document) valid() bool {
	if !opaque.Valid(d.ViewID) || d.ViewGeneration == 0 || d.DocumentGeneration == 0 {
		return false
	}
	switch d.EffectiveProviderState() {
	case ProviderHome:
		return d.ConversationID == ""
	case ProviderBound:
		return opaque.Valid(d.ConversationID)
	}
	return false
}

type Binding struct {
	Reservation Reservation
	Document    Document
}

// QuiescenceEvidence is mapped only from a validated Desktop Quiescent event.
// The application correlates that event to the exact retained result; a result,
// hidden view, disconnect or cancellation intent alone is not this evidence.
type QuiescenceEvidence struct {
	Binding   Binding
	ResultID  string
	Sequence  uint64
	Confirmed bool
}

// DisposalEvidence is mapped only from a confirmed Dispose response for the
// exact reservation. It covers cleanup when Prepare never bound a document.
// No program makes that step now; stored journals and retirements hold the value.
type DisposalEvidence struct {
	Reservation Reservation
	ResultID    string
	Confirmed   bool
}

// Result is metadata only. Answer bytes belong to the bounded delivery owner.
// Code is a classified identifier; raw errors, prompts and answers are excluded.
type Result struct {
	ID      string
	Outcome Outcome
	Code    string
}

// Valid checks the metadata shared by the queue and both result stores.
func (r Result) Valid() bool {
	if !opaque.Valid(r.ID) || !code(r.Code) {
		return false
	}
	switch r.Outcome {
	case Completed, Refused, Failed, CancelledOutcome, UnknownOutcome:
		return true
	default:
		return false
	}
}

// Snapshot is an Activity projection. Reading or rendering it acknowledges nothing.
type Snapshot struct {
	Identity             Identity
	Phase                Phase
	Reserved             bool
	Reservation          Reservation
	Bound                bool
	Binding              Binding
	SendIntent           bool
	Accepted             bool
	DeltaCount           uint64
	LastSequence         uint64
	OutstandingCallID    string // no program requests a call now; stored journals hold it
	HasResult            bool
	Result               Result
	DeliveryAcknowledged bool
	LifecycleSettled     bool
}

// Live reports whether the turn is still under way. An unknown effect is
// Unsettled; a phase that disagrees with the presence of a result is Invalid.
func (s Snapshot) Live() (bool, error) {
	if s.Phase == Unknown || (s.HasResult && s.Result.Outcome == UnknownOutcome) {
		return false, Unsettled
	}
	switch s.Phase {
	case Admitted, Pending, Running, AwaitingOwner:
		if s.HasResult {
			return false, Invalid
		}
		return true, nil
	case ResultReady, Delivered, Cancelled:
		if !s.HasResult {
			return false, Invalid
		}
		return false, nil
	default:
		return false, Invalid
	}
}

// NotSent is the code of a turn that Failed because its page is known not to have
// sent the message.
const NotSent = "SEND_NOT_SENT"

// Followable reports a completed turn that was delivered and settled, with no
// call left open.
func (s Snapshot) Followable() bool {
	return s.HasResult && s.Result.Outcome == Completed && s.DeliveryAcknowledged && s.LifecycleSettled && s.OutstandingCallID == ""
}

// Bare reports an admission that nothing has moved yet: not queued, without a
// page, a Send, a result or an outstanding call.
func (s Snapshot) Bare() bool {
	return s.Phase == Admitted && !s.Reserved && !s.Bound && !s.SendIntent && !s.HasResult && s.OutstandingCallID == ""
}

// Unsent reports whether the turn ended without its message: it was cancelled
// before its Send, or its page is known not to have sent it. A turn that was
// accepted was sent, whatever its result says.
func (s Snapshot) Unsent() bool {
	return s.HasResult && !s.Accepted &&
		(s.Result.Outcome == CancelledOutcome || s.Result.Outcome == Failed && s.Result.Code == NotSent)
}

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

func (t Turn) Snapshot() Snapshot {
	return Snapshot{Identity: t.identity(), Phase: t.phase, Reserved: t.reserved,
		Reservation: t.reservation, Bound: t.bound, Binding: t.binding, SendIntent: t.question.Sent(),
		Accepted: t.accepted, DeltaCount: t.deltaCount, LastSequence: t.lastSequence,
		OutstandingCallID: t.callID, HasResult: t.hasResult, Result: t.result, DeliveryAcknowledged: t.acknowledged,
		LifecycleSettled: t.settled}
}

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

func (t Turn) Finish(b Binding, result Result) (Turn, error) {
	if !t.matches(b) {
		return t, Correlation
	}
	if !result.Valid() {
		return t, Invalid
	}
	if t.hasResult {
		if t.result == result {
			return t, nil
		}
		return t, Conflict
	}
	if t.phase != Pending && t.phase != Running && t.phase != AwaitingOwner {
		return t, Transition
	}
	switch result.Outcome {
	case Completed:
		if t.phase != Running || !t.accepted || t.callID != "" {
			return t, Transition
		}
		if t.deltaCount == 0 {
			return t, NoDelta
		}
	case UnknownOutcome:
		if !t.question.Sent() {
			return t, Transition
		}
	case CancelledOutcome:
		// Generic provider results cannot prove cancellation/disposal. The current
		// Cancel path preserves the legacy unknown-after-Send policy; a future
		// confirmed cancellation path requires its own correlated evidence API.
		return t, Transition
	case Refused, Failed:
	default:
		return t, Invalid
	}
	t.hasResult, t.result, t.callID = true, result, ""
	t.phase = ResultReady
	if result.Outcome == UnknownOutcome {
		t.phase = Unknown
	}
	return t, nil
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

func (t Turn) Acknowledge(identity Identity, resultID string) (Turn, error) {
	if t.question.Recipient() != Run(identity) || !t.hasResult || resultID != t.result.ID {
		return t, Correlation
	}
	t.acknowledged = true
	if t.phase == ResultReady {
		t.phase = Delivered
	}
	// An acknowledged unknown remains unknown, never idle or reusable.
	return t, nil
}

// Settle requires affirmative, correlated quiescence after the latest delta.
// Unknown outcomes cannot be reconciled by ordinary cleanup observations.
func (t Turn) Settle(evidence QuiescenceEvidence) (Turn, error) {
	if !t.matches(evidence.Binding) {
		return t, Correlation
	}
	if !t.hasResult || t.result.Outcome == UnknownOutcome {
		return t, Unsettled
	}
	if evidence.ResultID != t.result.ID {
		return t, Correlation
	}
	if !evidence.Confirmed {
		return t, Unsettled
	}
	if evidence.Sequence <= t.lastSequence {
		return t, Sequence
	}
	t.settled = true
	return t, nil
}

// SettlePrepared requires confirmed disposal before a document was bound.
func (t Turn) SettlePrepared(evidence DisposalEvidence) (Turn, error) {
	if !t.reserved || t.reservation != evidence.Reservation {
		return t, Correlation
	}
	if t.bound || t.question.Sent() || !t.hasResult || t.result.Outcome != CancelledOutcome {
		return t, Unsettled
	}
	if evidence.ResultID != t.result.ID {
		return t, Correlation
	}
	if !evidence.Confirmed {
		return t, Unsettled
	}
	t.settled = true
	return t, nil
}

func (t Turn) Reusable() bool {
	return t.hasResult && t.result.Outcome != UnknownOutcome && t.acknowledged && t.settled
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
