package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
)

// AdmitQuery asks whether a command of this kind could be admitted now.
type AdmitQuery struct{ Kind admission.Command }

// AdmitResult is the code that would refuse it, empty where none does.
type AdmitResult struct{ Code string }

// Admit is the first look of Change alone, for an owner that has long checks to
// make before the change: it takes, stops and writes nothing, and it promises
// nothing. Change looks again.
func (s *Service) Admit(_ context.Context, query AdmitQuery) (*AdmitResult, error) {
	rule, known := admission.Of(query.Kind)
	switch {
	case s.deps.Records == nil:
		return &AdmitResult{Code: codeUnavailable}, nil
	case !known:
		return &AdmitResult{Code: codeInput}, nil
	case s.deps.Desktop.Facts().Closed:
		return &AdmitResult{Code: codeTransition}, nil
	}
	if code := rule.Refusal(s.facts()); code != "" && !(code == admission.ConnectorStop && s.changing()) {
		return &AdmitResult{Code: code}, nil
	}
	if rule.Changes() && s.taken() {
		return &AdmitResult{Code: codeTransition}, nil
	}
	return &AdmitResult{}, nil
}

// facts is who holds the authority now. A connector that is starting holds it
// as a running one does.
func (s *Service) facts() admission.Facts {
	busy, running := s.deps.Connector.Busy(), s.deps.Connector.Running()
	starting := s.deps.Connector.Starting()
	return admission.Facts{
		ConnectorRunning: busy || starting || running,
		Drainable:        !busy && !starting,
	}
}
