package updater

import (
	"context"

	"github.com/legrch/farol/modules/release/app/capabilities/outcome"
	"github.com/legrch/farol/modules/release/app/ports/client"
	release "github.com/legrch/farol/modules/release/domain"
	"github.com/legrch/farol/modules/release/infra/native/route"
)

// Files is one borrowed route set (client.UpdaterFiles).
type Files struct{ Routes route.Files }

var _ client.UpdaterFiles = Files{}

// Binding derives the journal's expected directory binding from the pinned
// update directory and the operation directory beneath it.
func (f Files) Binding() (release.JournalDirectory, bool) {
	if f.Routes.Operation == nil {
		return release.JournalDirectory{}, false
	}
	return release.JournalDirectory{
		Device: f.Routes.OperationIdentity.Device, Inode: f.Routes.OperationIdentity.Inode,
		ParentDevice: f.Routes.UpdateIdentity.Device, ParentInode: f.Routes.UpdateIdentity.Inode,
	}, true
}

// Log writes one diagnostic record under the borrowed operation directory.
func (f Files) Log(phase, code string) { write(f.Routes.Operation, phase, code) }

// routes holds one opened route.Routes (client.UpdaterRoutes).
type routes struct{ routes *route.Routes }

func (r routes) WithFiles(ctx context.Context, fn func(client.UpdaterFiles) error) error {
	if fn == nil {
		return r.routes.WithFiles(ctx, nil)
	}
	return r.routes.WithFiles(ctx, func(borrowed route.Files) error { return fn(Files{borrowed}) })
}

func (r routes) Close() error { return r.routes.Close() }

// files reads the route set an UpdaterFiles carries; anything else refuses.
func files(f client.UpdaterFiles) (route.Files, error) {
	borrowed, ok := f.(Files)
	if !ok {
		return route.Files{}, outcome.Fail(false)
	}
	return borrowed.Routes, nil
}
