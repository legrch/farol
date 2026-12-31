// Package session holds the context session of one task conversation: its
// epochs, the phases of a compaction and the checkpoint that carries an epoch
// into the next. It is pure; identities, times and digests are passed in.
package session

import (
	"slices"
	"strings"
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

// Code is why the session or a checkpoint refused.
type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	InvalidTransition Code = "CONTEXT_INVALID_TRANSITION"
	BindingMismatch   Code = "CHECKPOINT_BINDING_MISMATCH"
	OperationMismatch Code = "CHECKPOINT_OPERATION_MISMATCH"
	SourceMismatch    Code = "CHECKPOINT_SOURCE_MISMATCH"
	StaleEpoch        Code = "CHECKPOINT_STALE_EPOCH"
)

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

// in reports whether the session holds an operation in the given phase.
func (s Session) in(phase Phase) bool {
	return s.Phase == phase && s.Operation != nil
}

func (s Session) move(from, to Phase) (Session, error) {
	if !s.in(from) {
		return Session{}, InvalidTransition
	}
	s.Phase = to
	return s, nil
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

// BlockContext stops an open compaction. The code is bounded when stored, not
// here.
func (s Session) BlockContext(code string) (Session, error) {
	if s.Phase == Active || s.Operation == nil || code == "" {
		return Session{}, InvalidTransition
	}
	s.Phase, s.BlockedCode = Blocked, &code
	return s, nil
}
