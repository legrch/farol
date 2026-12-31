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
	if !ok || !s.in(OldEpochRetired) || done.Binding != s.binding || done.SourceEpoch != s.epoch {
		return false
	}
	o := s.operation
	if o.SummaryDispatch != ResultReceived || o.HostContextRef == nil || o.SourceEpoch != s.epoch || o.Request != done.Request {
		return false
	}
	a, b := o.CheckpointID, next.lastCheckpointID
	return a == b || a != nil && b != nil && *a == *b
}

func (s Session) MarkOldEpochRetired() (Session, error) {
	return s.move(HostContextConfirmed, OldEpochRetired)
}

func (s Session) ActivateNextEpoch() (Session, error) {
	if !s.in(OldEpochRetired) || s.operation.CheckpointID == nil || s.operation.HostContextRef == nil {
		return Session{}, domain.ErrContextTransition
	}
	done := s.operation
	s.epoch++
	s.phase, s.operation, s.blockedCode = Active, nil, nil
	s.lastCheckpointID, s.lastCompletedOperationID = done.CheckpointID, &done.OperationID
	s.lastCompletedRequest = &done.Request
	return s, nil
}

// ResumeSourceRetirementCleanup returns to the confirmed handoff, and only
// from a stop that happened while retiring the old source.
func (s Session) ResumeSourceRetirementCleanup() (Session, error) {
	if (s.phase != Blocked && s.phase != OutcomeUnknown) || s.operation == nil ||
		s.operation.CheckpointID == nil || s.operation.HostContextRef == nil || s.blockedCode == nil {
		return Session{}, domain.ErrContextTransition
	}
	switch *s.blockedCode {
	case retirementUnknown, retirementSuperseded, cleanupFailed, retirementStore:
		s.phase, s.blockedCode = HostContextConfirmed, nil
		return s, nil
	}
	return Session{}, domain.ErrContextTransition
}
