package handoff

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

// oneCall is the operations of one party. It lives for one call of theirs and is
// never stored.
type oneCall struct {
	s  *Service
	by capability.HandoffParty
}

// forCaller binds a party to a service. Connector composition binds the live slot
// before constructing this call.
func forCaller(s *Service, by capability.HandoffParty) oneCall {
	return oneCall{s: s, by: by}
}
