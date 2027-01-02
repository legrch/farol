package process

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Wait waits once, outside all gates, for the original started
// child. It records notification only, not terminal or cleanup proof. Failed,
// unknown or cancelled notifications cannot be retried through this command.
func (s *live) Wait(ctx context.Context) error {
	if ctx == nil {
		return fail("PROCESS_INPUT_INVALID", false)
	}
	s.gate.Lock()
	selected, err := s.ownedSelectionLocked()
	if err != nil {
		s.gate.Unlock()
		return err
	}
	if ctx.Err() != nil {
		s.gate.Unlock()
		return fail("PROCESS_CANCELLED", false)
	}
	if s.completionAttempted {
		defer s.gate.Unlock()
		if err := s.ownedCurrentLocked(s.completionOwner); err != nil {
			return err
		}
		if s.completionPending {
			return fail("PROCESS_COMPLETION_PENDING", false)
		}
		if s.completionFailure != nil {
			return s.completionFailure
		}
		if s.completed {
			return nil
		}
		return fail("PROCESS_COMPLETION_UNAVAILABLE", false)
	}
	s.completionAttempted, s.completionPending, s.completionOwner = true, true, selected
	notification, ok := selected.child.(clientport.ChildCompletion)
	if !ok {
		s.completionPending = false
		s.completionFailure = fail("PROCESS_COMPLETION_UNAVAILABLE", false)
		err := s.completionFailure
		s.gate.Unlock()
		return err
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
		if failure := s.completionFailure.(*domain.ProcessFailure); failure.Unknown {
			s.uncertain = true
		}
	} else {
		s.completed = true
	}
	if s.completionFailure != nil {
		return s.completionFailure
	}
	return nil
}

// ownedSelection captures local ownership, never current external authority.
// A comparable child identity is required to detect replacement even if another
// child reports the same handle. Production children are retained pointers.
type ownedSelection struct {
	child     clientport.Child
	handle    string
	intent    process.Intent
	connector process.ConnectorScope
}

// A boundary implementation may contain an uncomparable dynamic value or an
// invalid receiver. Keep recovery confined to this pure identity/handle check;
// unverifiable ownership fails closed before lifecycle or output calls.
func sameOwnedChild(child, original clientport.Child, handle string) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return child != nil && child == original && child.Handle() == handle
}

// Only pure identity and sticky local state are inspected under the app gate.
// No lease, admission, workspace or current connector authority is consulted.
func (s *live) ownedCurrentLocked(selected *ownedSelection) error {
	if !sameOwnedChild(s.child, selected.child, selected.handle) ||
		s.handle != selected.handle || !s.intent.Same(selected.intent) || s.connector != selected.connector {
		s.uncertain = true
		return fail("PROCESS_OUTCOME_UNKNOWN", true)
	}
	if s.uncertain || s.refusal != nil {
		return fail("PROCESS_OUTCOME_UNKNOWN", true)
	}
	if s.pending || !s.started {
		return fail("PROCESS_COMPLETION_UNAVAILABLE", false)
	}
	if s.cancelAttempted {
		if s.cancelFailure != nil || s.cancellation != nil && (s.cancellation.Handle != selected.handle ||
			(s.cancellation.Status != process.CancelStatusRequested && s.cancellation.Status != process.CancelStatusAlreadyTerminal)) {
			s.uncertain = true
			return fail("PROCESS_CANCEL_UNKNOWN", true)
		}
	}
	return nil
}

func (s *live) ownedSelectionLocked() (*ownedSelection, error) {
	if s.child == nil || !s.started || s.pending {
		return nil, fail("PROCESS_COMPLETION_UNAVAILABLE", false)
	}
	if !identifier(s.handle) || !sameOwnedChild(s.child, s.child, s.handle) {
		s.uncertain = true
		return nil, fail("PROCESS_OUTCOME_UNKNOWN", true)
	}
	selected := &ownedSelection{
		child:     s.child,
		handle:    s.handle,
		intent:    s.intent,
		connector: s.connector,
	}
	if err := s.ownedCurrentLocked(selected); err != nil {
		return nil, err
	}
	return selected, nil
}
