package check

import "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"

// Armed is one slot's original check. Replacing it clears both acknowledgements.
type Armed struct {
	ParentID               string
	Scope                  Scope
	Expected, Acknowledged string
	Sent                   bool
}

// RecordSend accepts only the dispatch whose full scope was armed.
func (a *Armed) RecordSend(parent string, scope Scope) bool {
	if a.ParentID != parent || a.Expected != scope.CheckID || a.Scope != scope {
		return false
	}
	a.Sent = true
	return true
}

// Observe applies the socket acknowledgement only after successful disclosure.
func (a *Armed) Observe(socket bool, query *string) *string {
	acknowledge, echo := ObserveStatus(a.Expected, a.Acknowledged, a.Sent, socket, query)
	if acknowledge {
		a.Acknowledged = a.Expected
	}
	return echo
}

// Confirmed requires the original attachment and socket acknowledgement for status.
func (a Armed) Confirmed(digest string) bool {
	switch a.Scope.Mode {
	case Status:
		return digest == a.Scope.AttachmentDigest && a.Scope.CheckID != "" && a.Scope.CheckID == a.Expected && a.Scope.CheckID == a.Acknowledged
	case Bootstrap:
		return true
	}
	return false
}

// Retire checks only the runtime and backend of the original binding.
func (a *Armed) Retire(parent string, scope Scope, binding wire.Binding) bool {
	if a.ParentID != parent || binding.RuntimeID != scope.RuntimeID || binding.BackendGeneration != scope.BackendGeneration || a.Expected != scope.CheckID {
		return false
	}
	*a = Armed{}
	return true
}
