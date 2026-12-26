package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// The owner of an update that is brought in (app/services/delivery) decides the
// order of these three; each is another service of this module.

// DeliverySearch finds the release that updates the installed one.
type DeliverySearch interface {
	Newer(context.Context, selection.Installed, selection.Channel) selection.Result
}

// DeliveryArchives brings an archive into a private folder and gives a kept one
// up. Every error is a *download.Failure.
type DeliveryArchives interface {
	Bring(ctx context.Context, folder, url string, archive download.Archive, received func(bytes int64)) (handle string, err error)
	GiveUp(ctx context.Context, folder, handle string, archive download.Archive) error
}

// LocalArchives reads an explicitly selected file without a remote fallback.
type LocalArchives interface {
	BringLocal(ctx context.Context, folder, path string, archive download.Archive) (handle string, err error)
}

// DeliveryPackages unpacks and judges a kept archive, and removes what ended
// processes left unpacked. Every error is a *download.Failure.
type DeliveryPackages interface {
	Open(ctx context.Context, folder, handle string, manifest selection.Manifest) (app string, unpacked client.PackageExtraction, err error)
	CleanUp(ctx context.Context, root string) lease.Report
}
