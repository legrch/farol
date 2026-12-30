// Package session holds the context session of one task conversation: its
// epochs, the phases of a compaction and the checkpoint that carries an epoch
// into the next. It is pure; identities, times and digests are passed in.
package session

import (
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

// Phase is how far the current compaction of a session has come.
type Phase string

const (
	Active               Phase = "active"
	Quiescing            Phase = "quiescing"
	CheckpointRequested  Phase = "checkpoint_requested"
	Validated            Phase = "validated"
	DurablyStored        Phase = "durably_stored"
	HandoffOffered       Phase = "handoff_offered"
	HostContextConfirmed Phase = "host_context_confirmed"
	OldEpochRetired      Phase = "old_epoch_retired"
	Blocked              Phase = "blocked"
	OutcomeUnknown       Phase = "outcome_unknown"
)

func (p Phase) Valid() bool {
	switch p {
	case Active, Quiescing, CheckpointRequested, Validated, DurablyStored, HandoffOffered, HostContextConfirmed, OldEpochRetired, Blocked, OutcomeUnknown:
		return true
	}
	return false
}

// Dispatch is what is known of the summary request of a compaction.
type Dispatch string

const (
	NotObserved    Dispatch = "not_observed"
	Observed       Dispatch = "observed"
	ResultReceived Dispatch = "result_received"
)

func (d Dispatch) Valid() bool { return d == NotObserved || d == Observed || d == ResultReceived }

// Code is why the session or a checkpoint refused.
type Code string

func (c Code) Error() string { return string(c) }

const (
	OperationInvalid    Code = "CONTEXT_OPERATION_INVALID"
	OperationConflict   Code = "CONTEXT_OPERATION_CONFLICT"
	OperationInProgress Code = "CONTEXT_OPERATION_IN_PROGRESS"
	InvalidTransition   Code = "CONTEXT_INVALID_TRANSITION"
	BindingMismatch     Code = "CHECKPOINT_BINDING_MISMATCH"
	OperationMismatch   Code = "CHECKPOINT_OPERATION_MISMATCH"
	SourceMismatch      Code = "CHECKPOINT_SOURCE_MISMATCH"
	StaleEpoch          Code = "CHECKPOINT_STALE_EPOCH"
)

// The blocked codes a confirmed handoff may resume retirement from.
const (
	retirementUnknown    = "SOURCE_RETIREMENT_UNKNOWN"
	retirementSuperseded = "SOURCE_RETIREMENT_SUPERSEDED"
	cleanupFailed        = "CONTEXT_SUMMARY_CLEANUP_FAILED"
	retirementStore      = "CONTEXT_RETIREMENT_STORE_FAILED"
)

// Operation is the compaction a session is in.
type Operation struct {
	Request
	SourceEpoch     int64
	SummaryDispatch Dispatch
	CheckpointID    *string
	HostContextRef  *string
}

// Session is the stored state of one context. A transition returns a new value
// and leaves its receiver unchanged.
type Session struct {
	Binding                  Binding
	Epoch                    int64
	Phase                    Phase
	Operation                *Operation
	LastCheckpointID         *string
	LastCompletedOperationID *string
	LastCompletedRequest     *Request
	BlockedCode              *string
}

// ThreadBinding preserves the stored convention: one task is both the host
// thread and session, with the last segment of the model as its mode.
func ThreadBinding(owner, profile, thread, model string) Binding {
	mode := model[strings.LastIndexByte(model, '/')+1:]
	if !named(mode) {
		mode = "default"
	}
	return Binding{
		OwnerID: owner, TaskID: thread, HostThreadID: thread, SessionID: thread,
		ProviderProfileID: profile, ModelID: model, Mode: mode,
	}
}

// Closed requires a loaded registry and the exact local binding before either
// settling a closed task or sweeping its files.
func (live Inventory) Closed(task TaskBinding, bindingFor func(string) Binding) bool {
	id := task.Binding.TaskID
	return live.Loaded && task.Readable && !slices.Contains(live.Tasks, id) && task.Binding == bindingFor(id)
}

// New is the first epoch of a binding.
func New(binding Binding) Session {
	return Session{Binding: binding, Epoch: 1, Phase: Active}
}

// SummaryAsk identifies the open summary, including its original boundary.
func (s Session) SummaryAsk() (SummaryAsk, bool) {
	if s.Operation == nil {
		return SummaryAsk{}, false
	}
	return SummaryAsk{Binding: s.Binding, Request: s.Operation.Request}, true
}

// SourceEpoch is the epoch the admission must still hold.
func (s Session) SourceEpoch() int64 {
	if s.Operation != nil {
		return s.Operation.SourceEpoch
	}
	return s.Epoch
}

// Completed identifies the summary accepted for this active epoch. An open
// offer or an older record without the completed request cannot prove it.
func (s Session) Completed() (Admission, bool) {
	done := s.LastCompletedRequest
	if s.Phase != Active || s.Operation != nil || done == nil ||
		s.LastCompletedOperationID == nil || *s.LastCompletedOperationID != done.OperationID {
		return Admission{}, false
	}
	return Admission{Binding: s.Binding, SourceEpoch: s.Epoch - 1, Request: *done}, true
}

// RetiredBy recognizes the one transition that needs durable completion proof.
// The checkpoint itself must still be read and matched after saving the session.
func (s Session) RetiredBy(next Session) bool {
	done, ok := next.Completed()
	if !ok || !s.in(OldEpochRetired) || done.Binding != s.Binding || done.SourceEpoch != s.Epoch {
		return false
	}
	o := s.Operation
	if o.SummaryDispatch != ResultReceived || o.HostContextRef == nil || o.SourceEpoch != s.Epoch || o.Request != done.Request {
		return false
	}
	a, b := o.CheckpointID, next.LastCheckpointID
	return a == b || a != nil && b != nil && *a == *b
}

// Value is the session in the key order of its record.
func (s Session) Value() codec.Object {
	var operation, last any
	if o := s.Operation; o != nil {
		operation = append(o.Request.Value(),
			codec.Member{Name: "sourceEpoch", Value: float64(o.SourceEpoch)}, codec.Member{Name: "summaryDispatch", Value: string(o.SummaryDispatch)},
			codec.Member{Name: "checkpointId", Value: orNull(o.CheckpointID)}, codec.Member{Name: "hostContextRef", Value: orNull(o.HostContextRef)})
	}
	if s.LastCompletedRequest != nil {
		last = s.LastCompletedRequest.Value()
	}
	return codec.Object{
		{Name: "binding", Value: s.Binding.Value()}, {Name: "epoch", Value: float64(s.Epoch)}, {Name: "phase", Value: string(s.Phase)},
		{Name: "operation", Value: operation}, {Name: "lastCheckpointId", Value: orNull(s.LastCheckpointID)},
		{Name: "lastCompletedOperationId", Value: orNull(s.LastCompletedOperationID)},
		{Name: "lastCompletedRequest", Value: last}, {Name: "blockedCode", Value: orNull(s.BlockedCode)},
	}
}

// Read reads the record schema of a session. A record written before the
// completed request was kept has no such key.
func Read(value any) (Session, bool) {
	f, ok := Fields(value, "binding", "epoch", "phase", "operation", "lastCheckpointId", "lastCompletedOperationId", "lastCompletedRequest?", "blockedCode")
	if !ok {
		return Session{}, false
	}
	var s Session
	var valid [7]bool
	s.Binding, valid[0] = ReadBinding(f["binding"])
	s.Epoch, valid[1] = Positive(f["epoch"])
	phase, _ := f["phase"].(string)
	s.Phase = Phase(phase)
	valid[2] = s.Phase.Valid()
	s.Operation, valid[3] = readOperation(f["operation"])
	s.LastCheckpointID, valid[4] = Nullable(f["lastCheckpointId"], identity)
	s.LastCompletedOperationID, valid[5] = Nullable(f["lastCompletedOperationId"], identity)
	s.BlockedCode, valid[6] = Nullable(f["blockedCode"], identity)
	if valid != [7]bool{true, true, true, true, true, true, true} {
		return Session{}, false
	}
	if raw := f["lastCompletedRequest"]; raw != nil {
		last, ok := ReadRequest(raw)
		if !ok || s.LastCompletedOperationID == nil || *s.LastCompletedOperationID != last.OperationID {
			return Session{}, false
		}
		s.LastCompletedRequest = &last
	}
	return s, true
}

func readOperation(value any) (*Operation, bool) {
	if value == nil {
		return nil, true
	}
	f, ok := Fields(value, "operationId", "source", "sourceBoundary", "sourceEpoch", "summaryDispatch", "checkpointId", "hostContextRef")
	if !ok {
		return nil, false
	}
	var o Operation
	var valid [5]bool
	o.Request, valid[0] = readRequest(f)
	o.SourceEpoch, valid[1] = Positive(f["sourceEpoch"])
	dispatch, _ := f["summaryDispatch"].(string)
	o.SummaryDispatch = Dispatch(dispatch)
	valid[2] = o.SummaryDispatch.Valid()
	o.CheckpointID, valid[3] = Nullable(f["checkpointId"], identity)
	o.HostContextRef, valid[4] = Nullable(f["hostContextRef"], identity)
	return &o, valid == [5]bool{true, true, true, true, true}
}

// BeginCompaction opens a compaction, or answers for the one already open or
// last completed. It never reopens one: the session comes back as it is.
func (s Session) BeginCompaction(request Request) (Session, error) {
	if !request.Valid() {
		return Session{}, OperationInvalid
	}
	if s.Operation != nil {
		if s.Operation.Request == request {
			return s, nil
		}
		return Session{}, OperationInProgress
	}
	if s.Phase != Active {
		return Session{}, InvalidTransition
	}
	if last := s.LastCompletedRequest; last != nil {
		if *last == request {
			return s, nil
		}
		if last.OperationID == request.OperationID ||
			(last.Source == request.Source && last.SourceBoundary == request.SourceBoundary) {
			return Session{}, OperationConflict
		}
	} else if s.LastCompletedOperationID != nil && *s.LastCompletedOperationID == request.OperationID {
		return Session{}, OperationConflict
	}
	s.Phase = Quiescing
	s.Operation = &Operation{Request: request, SourceEpoch: s.Epoch, SummaryDispatch: NotObserved}
	return s, nil
}

// in reports whether the session holds an operation in the given phase.
func (s Session) in(phase Phase) bool { return s.Phase == phase && s.Operation != nil }

func (s Session) move(from, to Phase) (Session, error) {
	if !s.in(from) {
		return Session{}, InvalidTransition
	}
	s.Phase = to
	return s, nil
}

// operation replaces the open operation with a changed copy.
func (s Session) operation(change func(*Operation)) Session {
	o := *s.Operation
	change(&o)
	s.Operation = &o
	return s
}

func (s Session) RequestCheckpoint() (Session, error) {
	return s.move(Quiescing, CheckpointRequested)
}

// RestoreActiveBeforeSummaryDispatch abandons a compaction whose summary was
// never seen to leave.
func (s Session) RestoreActiveBeforeSummaryDispatch() (Session, error) {
	if !s.in(CheckpointRequested) || s.Operation.SummaryDispatch != NotObserved {
		return Session{}, InvalidTransition
	}
	s.Phase, s.Operation, s.BlockedCode = Active, nil, nil
	return s, nil
}

// WithdrawUnsent abandons a compaction on proof that nothing of its summary
// left. An answer short of a result may be recorded already, and the proof
// outweighs it. A received result is never taken back.
func (s Session) WithdrawUnsent() (Session, error) {
	if !s.in(CheckpointRequested) || s.Operation.SummaryDispatch == ResultReceived {
		return Session{}, InvalidTransition
	}
	s.Phase, s.Operation, s.BlockedCode = Active, nil, nil
	return s, nil
}

func (s Session) MarkSummaryDispatchObserved() (Session, error) {
	if !s.in(CheckpointRequested) {
		return Session{}, InvalidTransition
	}
	switch s.Operation.SummaryDispatch {
	case Observed:
		return s, nil
	case NotObserved:
		return s.operation(func(o *Operation) { o.SummaryDispatch = Observed }), nil
	}
	return Session{}, InvalidTransition
}

// CheckpointIdentity is what a validated checkpoint says it was made for.
type CheckpointIdentity struct {
	CheckpointID, OperationID string
	Binding                   Binding
	Epoch                     int64
	Source                    Source
	SourceBoundary            string
}

func (s Session) RecordValidatedCheckpoint(checkpoint CheckpointIdentity) (Session, error) {
	if !s.in(CheckpointRequested) {
		return Session{}, InvalidTransition
	}
	switch {
	case s.Binding != checkpoint.Binding:
		return Session{}, BindingMismatch
	case checkpoint.Epoch != s.Epoch:
		return Session{}, StaleEpoch
	case checkpoint.OperationID != s.Operation.OperationID:
		return Session{}, OperationMismatch
	case checkpoint.Source != s.Operation.Source || checkpoint.SourceBoundary != s.Operation.SourceBoundary:
		return Session{}, SourceMismatch
	}
	s.Phase = Validated
	return s.operation(func(o *Operation) {
		o.SummaryDispatch, o.CheckpointID = ResultReceived, &checkpoint.CheckpointID
	}), nil
}

func (s Session) MarkCheckpointStored() (Session, error) {
	return s.move(Validated, DurablyStored)
}

func (s Session) OfferCheckpointHandoff() (Session, error) {
	return s.move(DurablyStored, HandoffOffered)
}

// Unconfirmed reports a compaction whose summary is complete and whose
// replacement the host was never heard to hold.
func (s Session) Unconfirmed() bool {
	return s.in(Validated) || s.in(DurablyStored) || s.in(HandoffOffered)
}

// ConfirmedByHost includes a confirmed handoff interrupted during retirement.
func (s Session) ConfirmedByHost() bool {
	if s.in(HostContextConfirmed) || s.in(OldEpochRetired) {
		return true
	}
	_, err := s.ResumeSourceRetirementCleanup()
	return err == nil
}

// GiveUpUnconfirmed abandons such a compaction. The epoch and the checkpoint it
// stands on stay as they were.
func (s Session) GiveUpUnconfirmed() (Session, error) {
	if !s.Unconfirmed() {
		return Session{}, InvalidTransition
	}
	s.Phase, s.Operation, s.BlockedCode = Active, nil, nil
	return s, nil
}

// RestoreStoredBeforeHostOffer takes back an offer the host never received.
func (s Session) RestoreStoredBeforeHostOffer() (Session, error) {
	return s.move(HandoffOffered, DurablyStored)
}

func (s Session) ConfirmHostContext(reference string) (Session, error) {
	if !s.in(HandoffOffered) || !named(reference) {
		return Session{}, InvalidTransition
	}
	s.Phase = HostContextConfirmed
	return s.operation(func(o *Operation) { o.HostContextRef = &reference }), nil
}

func (s Session) MarkOldEpochRetired() (Session, error) {
	return s.move(HostContextConfirmed, OldEpochRetired)
}

func (s Session) ActivateNextEpoch() (Session, error) {
	if !s.in(OldEpochRetired) || s.Operation.CheckpointID == nil || s.Operation.HostContextRef == nil {
		return Session{}, InvalidTransition
	}
	done := s.Operation
	s.Epoch++
	s.Phase, s.Operation, s.BlockedCode = Active, nil, nil
	s.LastCheckpointID, s.LastCompletedOperationID = done.CheckpointID, &done.OperationID
	s.LastCompletedRequest = &done.Request
	return s, nil
}

// BlockContext stops an open compaction. The code is bounded when stored, not
// here.
func (s Session) BlockContext(code string) (Session, error) {
	if s.Phase == Active || s.Operation == nil || code == "" {
		return Session{}, InvalidTransition
	}
	s.Phase, s.BlockedCode = Blocked, &code
	return s, nil
}

// MarkOutcomeUnknown records that the summary may have been sent and its result
// is not known. It is refused while nothing was seen to leave.
func (s Session) MarkOutcomeUnknown(code string) (Session, error) {
	if s.Phase == Active || s.Operation == nil || s.Operation.SummaryDispatch == NotObserved || code == "" {
		return Session{}, InvalidTransition
	}
	s.Phase, s.BlockedCode = OutcomeUnknown, &code
	return s, nil
}

// ResumeSourceRetirementCleanup returns to the confirmed handoff, and only
// from a stop that happened while retiring the old source.
func (s Session) ResumeSourceRetirementCleanup() (Session, error) {
	if (s.Phase != Blocked && s.Phase != OutcomeUnknown) || s.Operation == nil ||
		s.Operation.CheckpointID == nil || s.Operation.HostContextRef == nil || s.BlockedCode == nil {
		return Session{}, InvalidTransition
	}
	switch *s.BlockedCode {
	case retirementUnknown, retirementSuperseded, cleanupFailed, retirementStore:
		s.Phase, s.BlockedCode = HostContextConfirmed, nil
		return s, nil
	}
	return Session{}, InvalidTransition
}
