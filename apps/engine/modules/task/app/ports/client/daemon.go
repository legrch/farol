package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// CodexDaemon makes sure that the shared server of the host's home runs and says
// which one it is. It asks Codex to start it where it does not run; it never
// owns, stops or kills it. The host names the proven executable and the home;
// the socket is the one of that home. Its errors are *codex.Failure.
type CodexDaemon interface {
	Ensure(ctx context.Context, host CodexHost) (codex.Server, error)
}
