package client

import "github.com/legrch/farol/apps/engine/modules/chat/domain/turn"

// Host is the side of Route B that serves the Codex host, for what the owner of
// the turns decides without being asked. It must not call back into that owner
// before it returns.
type Host interface {
	// Ended: a turn's lifetime passed or the owner closed. The open response,
	// if the host still listens, fails with the code, and the pending call, if
	// there is one, is rejected.
	Ended(turn.Ending)
	// Changed: the task registry may hold a change that no call's answer
	// announced.
	Changed()
}
