package updater

import (
	"context"

	"github.com/legrch/farol/modules/release/app/port"
	"github.com/legrch/farol/modules/release/infra/native/helperroutes"
)

// Files is one borrowed route set (port.UpdaterFiles).
type Files struct{ Routes helperroutes.Files }

var _ port.UpdaterFiles = Files{}

// Binding derives the journal's expected directory binding from the pinned
// update directory and the operation directory beneath it.
func (f Files) Binding() (port.JournalDirectory, bool) {
	if f.Routes.Operation == nil {
		return port.JournalDirectory{}, false
	}
	return port.JournalDirectory{
		Device: f.Routes.OperationIdentity.Device, Inode: f.Routes.OperationIdentity.Inode,
		ParentDevice: f.Routes.UpdateIdentity.Device, ParentInode: f.Routes.UpdateIdentity.Inode,
	}, true
}

// Log writes one diagnostic record under the borrowed operation directory.
func (f Files) Log(phase, code string) { write(f.Routes.Operation, phase, code) }

// routes holds one opened helperroutes.Routes (port.UpdaterRoutes).
type routes struct{ routes *helperroutes.Routes }

func (r routes) WithFiles(ctx context.Context, fn func(port.UpdaterFiles) error) error {
	if fn == nil {
		return r.routes.WithFiles(ctx, nil)
	}
	return r.routes.WithFiles(ctx, func(borrowed helperroutes.Files) error { return fn(Files{borrowed}) })
}

func (r routes) Close() error { return r.routes.Close() }

// files reads the route set an UpdaterFiles carries; anything else refuses.
func files(f port.UpdaterFiles) (helperroutes.Files, error) {
	borrowed, ok := f.(Files)
	if !ok {
		return helperroutes.Files{}, port.UpdaterFail(false)
	}
	return borrowed.Routes, nil
}
