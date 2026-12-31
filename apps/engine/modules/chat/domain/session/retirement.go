package session

import "github.com/legrch/farol/apps/engine/modules/chat/domain"

// The blocked codes a confirmed handoff may resume retirement from.
const (
	retirementUnknown    = "SOURCE_RETIREMENT_UNKNOWN"
	retirementSuperseded = "SOURCE_RETIREMENT_SUPERSEDED"
	cleanupFailed        = "CONTEXT_SUMMARY_CLEANUP_FAILED"
	retirementStore      = "CONTEXT_RETIREMENT_STORE_FAILED"
)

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

func (s Session) MarkOldEpochRetired() (Session, error) {
	return s.move(HostContextConfirmed, OldEpochRetired)
}

func (s Session) ActivateNextEpoch() (Session, error) {
	if !s.in(OldEpochRetired) || s.Operation.CheckpointID == nil || s.Operation.HostContextRef == nil {
		return Session{}, domain.ErrContextTransition
	}
	done := s.Operation
	s.Epoch++
	s.Phase, s.Operation, s.BlockedCode = Active, nil, nil
	s.LastCheckpointID, s.LastCompletedOperationID = done.CheckpointID, &done.OperationID
	s.LastCompletedRequest = &done.Request
	return s, nil
}

// ResumeSourceRetirementCleanup returns to the confirmed handoff, and only
// from a stop that happened while retiring the old source.
func (s Session) ResumeSourceRetirementCleanup() (Session, error) {
	if (s.Phase != Blocked && s.Phase != OutcomeUnknown) || s.Operation == nil ||
		s.Operation.CheckpointID == nil || s.Operation.HostContextRef == nil || s.BlockedCode == nil {
		return Session{}, domain.ErrContextTransition
	}
	switch *s.BlockedCode {
	case retirementUnknown, retirementSuperseded, cleanupFailed, retirementStore:
		s.Phase, s.BlockedCode = HostContextConfirmed, nil
		return s, nil
	}
	return Session{}, domain.ErrContextTransition
}
