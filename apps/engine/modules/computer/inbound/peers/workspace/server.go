// Package workspace publishes the one read of Computer's workspaces that another
// module calls.
package workspace

import (
	"context"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
)

// workspaces is what this contract asks of the workspace service.
type workspaces interface {
	ReadFile(context.Context, workspacesvc.ReadFileQuery) (*workspacesvc.ReadFileResult, error)
}

type Server struct {
	service workspaces
}

func New(service workspaces) *Server {
	return &Server{service: service}
}

// Failure is safe to cross the module boundary. No raw native error is exposed.
type Failure struct {
	Code   string
	Source string
	Retry  string
	// Excluded says that an exclusion refuses the path.
	Excluded bool
}

func (f *Failure) Error() string {
	return f.Code + " (" + f.Source + ")"
}
