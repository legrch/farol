//go:build !darwin && !linux

package daemon

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Connections attaches to nothing here.
type Connections struct{}

func NewConnections(string) *Connections {
	return &Connections{}
}

func (*Connections) Attach(context.Context, clientport.CodexHost) (clientport.CodexConnection, error) {
	return nil, &domain.CodexFailure{Code: codex.RouteUnavailable}
}

// Daemon asks nothing here.
type Daemon struct{}

func NewDaemon(string, string, clientport.Signatures) *Daemon {
	return &Daemon{}
}

func (*Daemon) Ensure(context.Context, clientport.CodexHost) (codex.Server, error) {
	return codex.Server{}, &domain.CodexFailure{Code: codex.DaemonUnavailable}
}

func (*Daemon) Find(context.Context, clientport.CodexHost) (*codex.Server, error) {
	return nil, &domain.CodexFailure{Code: codex.DaemonUnavailable}
}

func (*Daemon) Close(context.Context) error {
	return nil
}
