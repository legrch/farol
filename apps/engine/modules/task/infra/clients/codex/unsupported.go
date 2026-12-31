//go:build !darwin && !linux

package codex

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type unavailableBoundary struct{}

// ServerOf measures no server here.
func ServerOf(string) codex.ServerIdentity {
	return codex.ServerIdentity{}
}

func NativeBoundary() Boundary {
	return unavailableBoundary{}
}

func nativeBoundaries() (func() Boundary, func() int) {
	return NativeBoundary, func() int { return 0 }
}

func (unavailableBoundary) Verify(context.Context, Selection) error {
	return domain.ErrUnavailable
}

func (unavailableBoundary) Launch(context.Context, Selection) (Process, error) {
	return nil, domain.ErrUnavailable
}

// Revisions reads nothing where the Git metadata reader does not exist.
type Revisions struct{}

func (Revisions) Head(context.Context, task.Root) (string, error) {
	return "", domain.ErrUnavailable
}

// Folders measures nothing here.
type Folders struct{}

func (Folders) Measure(string) (task.Root, error) {
	return task.Root{}, domain.ErrUnavailable
}

func (Folders) Shares(context.Context, task.Root) error {
	return domain.ErrUnavailable
}

func (Folders) Repository(context.Context, string) (task.Root, error) {
	return task.Root{}, domain.ErrUnavailable
}

// Connections attaches to nothing here.
type Connections struct{}

func NewConnections(string) *Connections {
	return &Connections{}
}

func NewRouteConnections(string) *Connections {
	return &Connections{}
}

func (*Connections) Attach(context.Context, client.CodexHost) (client.CodexConnection, error) {
	return nil, &domain.CodexFailure{Code: codex.RouteUnavailable}
}

// Daemon asks nothing here.
type Daemon struct{}

func NewDaemon(string, string, client.Signatures) *Daemon {
	return &Daemon{}
}

func (*Daemon) Ensure(context.Context, client.CodexHost) (codex.Server, error) {
	return codex.Server{}, &domain.CodexFailure{Code: codex.DaemonUnavailable}
}

func (*Daemon) Find(context.Context, client.CodexHost) (codex.Server, bool, error) {
	return codex.Server{}, false, &domain.CodexFailure{Code: codex.DaemonUnavailable}
}

func (*Daemon) Close(context.Context) error {
	return nil
}
