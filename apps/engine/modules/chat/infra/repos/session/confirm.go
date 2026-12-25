package session

// When a retired epoch's completion is written, and when a stored operation
// counts as completed.

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	completionAdmissionMismatch = Code("CONTEXT_COMPLETION_ADMISSION_MISMATCH")
	completionCorrupt           = Code("CONTEXT_COMPLETION_CORRUPT")
)

func requested(checkpoint session.Envelope) session.Request {
	return session.Request{
		OperationID: checkpoint.OperationID, Source: checkpoint.Source, SourceBoundary: checkpoint.SourceBoundary,
	}
}

func equal(a, b *string) bool { return a == b || (a != nil && b != nil && *a == *b) }

// retiredEpoch is the durable step from a retired epoch to the next active one,
// which writes completion evidence: the retired epoch and what completed it.
func retiredEpoch(existing, next session.Session) (int64, session.Request, bool) {
	o, done := existing.Operation, next.LastCompletedRequest
	ok := existing.Phase == session.OldEpochRetired && o != nil &&
		o.SummaryDispatch == session.ResultReceived && o.HostContextRef != nil && o.SourceEpoch == existing.Epoch &&
		next.Phase == session.Active && next.Operation == nil && next.Epoch == existing.Epoch+1 &&
		done != nil && o.Request == *done &&
		next.LastCompletedOperationID != nil && *next.LastCompletedOperationID == o.OperationID &&
		equal(next.LastCheckpointID, o.CheckpointID)
	if !ok {
		return 0, session.Request{}, false
	}
	return existing.Epoch, *done, true
}

// admitted requires both admission records of an operation.
func (s *Store) admitted(asked session.Admission) error {
	boundary, epoch := s.admissionFiles(asked)
	for _, path := range []string{epoch, boundary} {
		original, found, err := s.admission(path)
		if err != nil {
			return err
		}
		if !found || original.Conflict(asked) != "" {
			return refused(completionAdmissionMismatch)
		}
	}
	return nil
}

func (s *Store) completion(binding session.Binding, operationID string) (Completion, bool, error) {
	proof, found, err := record(s, s.layout.Completion(binding, operationID), s.limits.CompletionClass(),
		func(value any) (Completion, error) { return DecodeCompletion(value, binding, operationID) })
	if err != nil || !found {
		return proof, found, err
	}
	return proof, true, s.admitted(proof.Admission)
}

// confirmed reports whether the operation is proven completed: by the head
// checkpoint of an active session, or by evidence of an earlier epoch.
func (s *Store) confirmed(binding session.Binding, operationID string) (bool, error) {
	current, found, err := s.load(binding)
	if err != nil {
		return false, err
	}
	done := current.LastCompletedRequest
	if !found || current.Binding != binding || current.Phase != session.Active || current.Operation != nil ||
		current.LastCompletedOperationID == nil || done == nil || current.LastCheckpointID == nil {
		return false, nil
	}
	head, found, err := s.checkpoint(binding, *current.LastCheckpointID)
	if err != nil {
		return false, err
	}
	if !found || head.OperationID != *current.LastCompletedOperationID || head.Epoch+1 != current.Epoch ||
		requested(head) != *done {
		return false, nil
	}
	proof, proven, err := s.completion(binding, operationID)
	if err != nil {
		return false, err
	}
	if head.OperationID == operationID {
		return !proven || (proof.Admission.SourceEpoch == head.Epoch && proof.CheckpointID == head.CheckpointID &&
			proof.CheckpointSHA256 == Digest(head.Value())), nil
	}
	originals, err := s.checkpoints(binding)
	if err != nil {
		return false, err
	}
	var own []session.Envelope
	for _, stored := range originals {
		if stored.envelope.OperationID == operationID {
			own = append(own, stored.envelope)
		}
	}
	// Without evidence recorded before pruning, only the original proves it.
	if !proven {
		return len(own) == 1 && own[0].Epoch < head.Epoch, nil
	}
	if proof.Admission.SourceEpoch >= head.Epoch {
		return false, nil
	}
	return len(own) == 0 || (len(own) == 1 && own[0].CheckpointID == proof.CheckpointID &&
		Digest(own[0].Value()) == proof.CheckpointSHA256), nil
}

// operations are the ids of every operation the store holds a trace of. closing
// says that the whole context is to go, and only then is the admission of a
// session that was never stored no trace: until a compaction of it runs, it
// still keeps the source of its operation.
func (s *Store) operations(binding session.Binding, closing bool) (map[string]bool, error) {
	ids := map[string]bool{}
	current, stored, err := s.load(binding)
	if err != nil {
		return nil, err
	}
	if stored {
		if current.Binding != binding {
			return nil, refused(publicationBinding)
		}
		if current.Operation != nil {
			ids[current.Operation.OperationID] = true
		}
		if id := current.LastCompletedOperationID; id != nil {
			ids[*id] = true
		}
	}
	retirement, found, err := s.retirement(binding)
	if err != nil {
		return nil, err
	}
	if found {
		ids[retirement.OperationID] = true
	}
	if err := s.completed(binding, ids); err != nil {
		return nil, err
	}
	attempts, err := s.attempts(binding)
	if err != nil {
		return nil, err
	}
	for _, attempt := range attempts {
		ids[attempt.OperationID] = true
	}
	checkpoints, err := s.checkpoints(binding)
	if err != nil {
		return nil, err
	}
	for _, checkpoint := range checkpoints {
		ids[checkpoint.envelope.OperationID] = true
	}
	abandoned := func(admission session.Admission) (bool, error) {
		if !stored && !closing {
			return false, nil
		}
		return s.abandoned(binding, current, stored, admission)
	}
	return ids, s.recorded(binding, ids, abandoned)
}

// completed adds the operations that have completion evidence.
func (s *Store) completed(binding session.Binding, ids map[string]bool) error {
	entries, err := names(s.layout.Task(binding))
	if err != nil {
		return err
	}
	for _, name := range entries {
		if !prefixed(name, "completion-") {
			continue
		}
		operation, found, err := record(s, s.layout.Task(binding)+"/"+name, s.limits.CompletionClass(),
			func(value any) (string, error) { return completedOperation(value) })
		if err != nil {
			return err
		}
		if !found {
			return refused(completionCorrupt)
		}
		if !strings.HasSuffix(s.layout.Completion(binding, operation), "/"+name) {
			return refused(completionMismatch)
		}
		if _, _, err := s.completion(binding, operation); err != nil {
			return err
		}
		ids[operation] = true
	}
	return nil
}

// recorded adds the operations named by summaries and admissions. An abandoned
// admission is no operation: there is nothing of it to prove.
func (s *Store) recorded(binding session.Binding, ids map[string]bool, abandoned func(session.Admission) (bool, error)) error {
	for _, directory := range []string{s.layout.Summaries(binding), s.layout.Epochs(binding), s.layout.Boundaries(binding)} {
		entries, err := names(directory)
		if err != nil {
			return err
		}
		for _, name := range entries {
			if !operationRecord(name) {
				continue
			}
			path := directory + "/" + name
			if directory == s.layout.Summaries(binding) {
				summary, found, err := s.summary(path, binding)
				if err != nil {
					return err
				}
				if found {
					ids[summary.OperationID] = true
				}
				continue
			}
			admission, found, err := s.admission(path)
			if err != nil {
				return err
			}
			if found && admission.Binding != binding {
				return refused(publicationBinding)
			}
			if !found {
				continue
			}
			over, err := abandoned(admission)
			if err != nil {
				return err
			}
			if !over {
				ids[admission.Request.OperationID] = true
			}
		}
	}
	return nil
}
