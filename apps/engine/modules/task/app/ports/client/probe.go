package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// CodexProbe runs the saved Codex executable twice, for its version and for the
// schema it generates, and reads what that proves. Nothing runs unless the file
// at the saved path has the saved bytes: another one is HostRecheck. Each run is bounded in time
// and output and everything it started has ended when Probe returns. It starts
// no task, opens no connection and reads no profile. Its errors are
// *domain.CodexFailure.
type CodexProbe interface {
	Probe(ctx context.Context, selected codex.Selected) (codex.Probed, error)
}

// CodexPick runs a Codex executable that the owner picked, of which nothing is
// saved: the name may be a link, and expected is what a search read there, nil
// where none did. Anything else is CandidateStale and does not run. Only the
// bytes that were read run, under the bounds of CodexProbe. Its errors are
// *domain.CodexFailure.
type CodexPick interface {
	Pick(ctx context.Context, name string, expected *codex.Expected) (codex.Probed, error)
}

// CodexHost is one running Codex: the executable whose bytes were proven, the
// socket it listens on and the home it has to report.
type CodexHost struct {
	Executable, SHA256, Socket, Home string
	// Server is the one that has to listen at Socket. Zero demands none.
	Server codex.ServerIdentity
}

// CodexConnections attaches to a Codex that already runs and starts none. Its
// errors, and those of the connection, are *domain.CodexFailure.
type CodexConnections interface {
	Attach(ctx context.Context, host CodexHost) (CodexConnection, error)
}

// CodexConnection only reads the projects and the models of that Codex and one
// thread.
type CodexConnection interface {
	Projects(ctx context.Context) ([]codex.Project, error)
	Models(ctx context.Context) ([]codex.RuntimeModel, error)
	Thread(ctx context.Context, id string) (codex.Thread, error)
	// Same refuses once the socket or the executable is another file.
	Same(ctx context.Context) error
	// Close ends the owned proxy. An error says that its exit was not seen.
	Close() error
}

// CodexFolders measures folders and reads their Git metadata without running Git.
type CodexFolders interface {
	// Measure is the physical identity of a directory that is no link and is
	// reached through none.
	Measure(path string) (task.Root, error)
	// Shares refuses a measured folder that is no longer that one, or whose Git
	// common directory is not the one it names.
	Shares(ctx context.Context, root task.Root) error
	// Repository proves a folder that is a repository of its own with a commit,
	// named by its canonical path. It refuses with domain.ErrAgentProject.
	Repository(ctx context.Context, path string) (task.Root, error)
}
