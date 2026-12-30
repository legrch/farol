package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// WaitForCompletionCommand waits for the one started child.
type WaitForCompletionCommand struct{}

// WaitForCompletionResult reports only that the notification arrived.
type WaitForCompletionResult struct{}

// WaitForCompletion waits once, outside all gates, for the original started
// child. It records notification only, not terminal or cleanup proof. Failed,
// unknown or cancelled notifications cannot be retried through this service.
func (s *Service) WaitForCompletion(ctx context.Context, _ WaitForCompletionCommand) (*WaitForCompletionResult, error) {
	if s == nil || ctx == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	s.gate.Lock()
	selected, err := s.ownedSelectionLocked()
	if err != nil {
		s.gate.Unlock()
		return nil, err
	}
	if ctx.Err() != nil {
		s.gate.Unlock()
		return nil, fail("PROCESS_CANCELLED", false)
	}
	if s.completionAttempted {
		defer s.gate.Unlock()
		if err := s.ownedCurrentLocked(s.completionOwner); err != nil {
			return nil, err
		}
		if s.completionPending {
			return nil, fail("PROCESS_COMPLETION_PENDING", false)
		}
		if s.completionFailure != nil {
			return nil, s.completionFailure
		}
		if s.completed {
			return &WaitForCompletionResult{}, nil
		}
		return nil, fail("PROCESS_COMPLETION_UNAVAILABLE", false)
	}
	s.completionAttempted, s.completionPending, s.completionOwner = true, true, selected
	notification, ok := selected.child.(client.ChildCompletion)
	if !ok {
		s.completionPending = false
		s.completionFailure = fail("PROCESS_COMPLETION_UNAVAILABLE", false)
		err := s.completionFailure
		s.gate.Unlock()
		return nil, err
	}
	s.gate.Unlock()
	err = notification.WaitForCompletion(ctx)
	s.gate.Lock()
	defer s.gate.Unlock()
	s.completionPending = false
	if ownerErr := s.ownedCurrentLocked(selected); ownerErr != nil {
		s.completionFailure = ownerErr
	} else if ctx.Err() != nil {
		s.completionFailure = fail("PROCESS_CANCELLED", false)
	} else if err != nil {
		s.completionFailure = boundary(err)
		if failure := s.completionFailure.(*processdomain.Failure); failure.Unknown {
			s.uncertain = true
		}
	} else {
		s.completed = true
	}
	if s.completionFailure != nil {
		return nil, s.completionFailure
	}
	return &WaitForCompletionResult{}, nil
}

func (s *Service) ownedSelectionLocked() (*ownedSelection, error) {
	if s.child == nil || !s.started || s.pending {
		return nil, fail("PROCESS_COMPLETION_UNAVAILABLE", false)
	}
	if !identifier(s.handle) || !sameOwnedChild(s.child, s.child, s.handle) {
		s.uncertain = true
		return nil, fail("PROCESS_OUTCOME_UNKNOWN", true)
	}
	selected := &ownedSelection{child: s.child, handle: s.handle, intent: s.intent}
	if s.connector != nil {
		scope := *s.connector
		selected.connector = &scope
	}
	if err := s.ownedCurrentLocked(selected); err != nil {
		return nil, err
	}
	return selected, nil
}
