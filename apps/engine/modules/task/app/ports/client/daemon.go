package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// CodexDaemon says which shared server of the host's home runs, and makes sure of
// one where it is asked to. Ensure asks Codex to start it where it does not run;
// it never owns, stops or kills it. The host names the proven executable and the home;
// the socket is the one of that home. Its errors are *domain.CodexFailure.
type CodexDaemon interface {
	Ensure(ctx context.Context, host CodexHost) (codex.Server, error)
	// Find observes the server as Ensure does and never starts one. Without a
	// server it answers false.
	Find(context.Context, CodexHost) (codex.Server, bool, error)
}
