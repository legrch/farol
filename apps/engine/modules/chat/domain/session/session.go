// Package session holds the context session of one task conversation: its
// epochs, the phases of a compaction and the checkpoint that carries an epoch
// into the next. It is pure; identities, times and digests are passed in.
package session

import (
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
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

// Session is the stored state of one context. A transition returns a new value
// and leaves its receiver unchanged.
type Session struct {
	binding                  Binding
	epoch                    int64
	phase                    Phase
	operation                *Operation
	lastCheckpointID         *string
	lastCompletedOperationID *string
	lastCompletedRequest     *Request
	blockedCode              *string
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
	return Session{binding: binding, epoch: 1, phase: Active}
}

// What a getter points to is a copy, so that a session changes only by a move.
func (s Session) Binding() Binding { return s.binding }
func (s Session) Epoch() int64     { return s.epoch }
func (s Session) Phase() Phase     { return s.phase }

func (s Session) LastCheckpointID() *string {
	return owned(s.lastCheckpointID)
}

func (s Session) LastCompletedOperationID() *string {
	return owned(s.lastCompletedOperationID)
}

func (s Session) BlockedCode() *string {
	return owned(s.blockedCode)
}

func (s Session) Operation() *Operation {
	if s.operation == nil {
		return nil
	}
	copy := *s.operation
	copy.CheckpointID, copy.HostContextRef = owned(copy.CheckpointID), owned(copy.HostContextRef)
	return &copy
}

func (s Session) LastCompletedRequest() *Request {
	if s.lastCompletedRequest == nil {
		return nil
	}
	copy := *s.lastCompletedRequest
	return &copy
}

// SummaryAsk identifies the open summary, including its original boundary.
func (s Session) SummaryAsk() (SummaryAsk, bool) {
	if s.operation == nil {
		return SummaryAsk{}, false
	}
	return SummaryAsk{Binding: s.binding, Request: s.operation.Request}, true
}

// SourceEpoch is the epoch the admission must still hold.
func (s Session) SourceEpoch() int64 {
	if s.operation != nil {
		return s.operation.SourceEpoch
	}
	return s.epoch
}

// Completed identifies the summary accepted for this active epoch. An open
// offer or an older record without the completed request cannot prove it.
func (s Session) Completed() (Admission, bool) {
	done := s.lastCompletedRequest
	if s.phase != Active || s.operation != nil || done == nil ||
		s.lastCompletedOperationID == nil || *s.lastCompletedOperationID != done.OperationID {
		return Admission{}, false
	}
	return Admission{Binding: s.binding, SourceEpoch: s.epoch - 1, Request: *done}, true
}

// in reports whether the session holds an operation in the given phase.
func (s Session) in(phase Phase) bool {
	return s.phase == phase && s.operation != nil
}

func (s Session) move(from, to Phase) (Session, error) {
	if !s.in(from) {
		return Session{}, domain.ErrContextTransition
	}
	s.phase = to
	return s, nil
}

// RestoreActiveBeforeSummaryDispatch abandons a compaction whose summary was
// never seen to leave.
func (s Session) RestoreActiveBeforeSummaryDispatch() (Session, error) {
	if !s.in(CheckpointRequested) || s.operation.SummaryDispatch != NotObserved {
		return Session{}, domain.ErrContextTransition
	}
	s.phase, s.operation, s.blockedCode = Active, nil, nil
	return s, nil
}

// WithdrawUnsent abandons a compaction on proof that nothing of its summary
// left. An answer short of a result may be recorded already, and the proof
// outweighs it. A received result is never taken back.
func (s Session) WithdrawUnsent() (Session, error) {
	if !s.in(CheckpointRequested) || s.operation.SummaryDispatch == ResultReceived {
		return Session{}, domain.ErrContextTransition
	}
	s.phase, s.operation, s.blockedCode = Active, nil, nil
	return s, nil
}

func (s Session) MarkSummaryDispatchObserved() (Session, error) {
	if !s.in(CheckpointRequested) {
		return Session{}, domain.ErrContextTransition
	}
	switch s.operation.SummaryDispatch {
	case Observed:
		return s, nil
	case NotObserved:
		return s.amend(func(o *Operation) { o.SummaryDispatch = Observed }), nil
	}
	return Session{}, domain.ErrContextTransition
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
		return Session{}, domain.ErrContextTransition
	}
	s.phase, s.operation, s.blockedCode = Active, nil, nil
	return s, nil
}

// BlockContext stops an open compaction. The code is bounded when stored, not
// here.
func (s Session) BlockContext(code string) (Session, error) {
	if s.phase == Active || s.operation == nil || code == "" {
		return Session{}, domain.ErrContextTransition
	}
	s.phase, s.blockedCode = Blocked, &code
	return s, nil
}
