package handoff

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

// oneCall is the operations of one caller. It lives for one call of theirs and is
// never stored.
type oneCall struct {
	s      *Service
	caller capability.HandoffCaller
}

// forCaller binds a caller to a service. Connector composition binds the live slot
// before constructing this call. Desktop Stop uses its own owner authority.
func forCaller(s *Service, caller capability.HandoffCaller) oneCall {
	return oneCall{s: s, caller: caller}
}
