package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// CodexPick checks an executable selected by the owner. Its name can point
// through a link. When discovery supplies a path and digest, a mismatch
// returns CandidateStale before execution. Both runs use bounded time and
// output and an empty home. Failures are *domain.CodexFailure.
type CodexPick interface {
	Pick(context.Context, PickParams) (codex.Probed, error)
}

type PickParams struct {
	Name     string
	Expected *codex.Expected
}

// CodexHost is one running Codex: the executable whose bytes were proven, the
// socket it listens on and the home it has to report.
type CodexHost struct {
	Executable string
	SHA256     string
	Socket     string
	Home       string
	// Server is the one that has to listen at Socket. Zero demands none.
	Server codex.ServerIdentity
}

// CodexConnections attaches to a Codex that already runs and starts none. Its
// errors, and those of the connection, are *domain.CodexFailure.
type CodexConnections interface {
	Attach(ctx context.Context, host CodexHost) (CodexConnection, error)
}

// CodexConnection only reads the projects and the models of that Codex.
type CodexConnection interface {
	Projects(ctx context.Context) ([]codex.Project, error)
	Models(ctx context.Context) ([]codex.RuntimeModel, error)
	// Same refuses once the socket or the executable is another file.
	Same(ctx context.Context) error
	// Close ends the owned proxy. An error says that its exit was not seen.
	Close() error
}

// CodexFolders checks repository roots without running Git.
type CodexFolders interface {
	// Repository proves a folder that is a repository of its own with a commit,
	// named by its canonical path. It refuses with domain.ErrAgentProject.
	Repository(ctx context.Context, path string) (task.Root, error)
}
