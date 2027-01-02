package boundary

import (
	"context"
	"io"

	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Boundary is consumer-owned. Verify measures the selected executable, socket,
// physical project/writer and shared Git identity, and for a selection that only
// stops no project, writer or Git identity. Launch returns only the
// selected proxy's pipes; never an alternate socket, daemon or executor.
type Boundary interface {
	Verify(context.Context, selectionclient.Selection) error
	Launch(context.Context, selectionclient.Selection) (Process, error)
}

// Process belongs to this connection only. Close stops its exact proxy once;
// Wait proves its exit. Proxy cleanup never proves provider task cancellation.
type Process interface {
	io.ReadWriteCloser
	Wait(context.Context) error
}
