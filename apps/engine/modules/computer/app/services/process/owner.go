package process

import (
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// ownedSelection captures local ownership, never current external authority.
// A comparable child identity is required to detect replacement even if another
// child reports the same handle. Production children are retained pointers.
type ownedSelection struct {
	child     client.Child
	handle    string
	intent    processdomain.Intent
	connector *processdomain.ConnectorScope
}

// A boundary implementation may contain an uncomparable dynamic value or an
// invalid receiver. Keep recovery confined to this pure identity/handle check;
// unverifiable ownership fails closed before lifecycle or output calls.
func sameOwnedChild(child, original client.Child, handle string) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return child != nil && child == original && child.Handle() == handle
}

// Only pure identity and sticky local state are inspected under the app gate.
// No lease, admission, workspace or current connector authority is consulted.
func (s *Service) ownedCurrentLocked(selected *ownedSelection) error {
	sameConnector := s.connector == nil && selected.connector == nil ||
		s.connector != nil && selected.connector != nil && *s.connector == *selected.connector
	if !sameOwnedChild(s.child, selected.child, selected.handle) ||
		s.handle != selected.handle || !s.intent.Same(selected.intent) || !sameConnector {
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
			(s.cancellation.Status != processdomain.CancelStatusRequested && s.cancellation.Status != processdomain.CancelStatusAlreadyTerminal)) {
			s.uncertain = true
			return fail("PROCESS_CANCEL_UNKNOWN", true)
		}
	}
	return nil
}
