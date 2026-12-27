package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// PackageStage owns the disposable folders that kept archives are unpacked in.
type PackageStage interface {
	// Begin holds the kept archive of that handle open, and makes a new folder
	// for it under the private directory root, with its lease. An error is a
	// *download.Failure, and then no folder is left.
	Begin(ctx context.Context, root, handle string, archive download.Archive) (PackageExtraction, error)
	// Cleanup removes what ended processes left behind under the update root,
	// and only what its lease proves to be theirs.
	Cleanup(ctx context.Context, root string) lease.Report
}

// ArchivePin holds the verified archive across publication.
type ArchivePin interface {
	Unchanged() bool
	Close()
}

// PackageExtraction is one unpacked archive. Every error is a *download.Failure;
// one that is Unknown leaves the folder, because something may still write there.
type PackageExtraction interface {
	// Root is the folder.
	Root() string
	// PinBundle holds the extracted application until Remove. SameBundle
	// checks directory identity only. Contents are measured separately.
	PinBundle() error
	SameBundle() bool
	PinArchive(context.Context) (ArchivePin, error)
	// MatchesBundle binds a directory observation to the pinned application.
	MatchesBundle(delivery.Identity) bool
	// Place moves only that application, once, then measures its contents.
	Place(ctx context.Context, root, id, digest string, fence func(context.Context) error) error
	// Extract unpacks the held archive and returns what the extractor printed.
	Extract(context.Context) ([]byte, error)
	// Document reads a file of the package, of at most limit bytes. digest, when
	// it is not empty, is what the bytes must be.
	Document(name string, limit int64, digest string) ([]byte, error)
	// Measure reads the whole bundle and returns what it is.
	Measure(context.Context, selection.Manifest) ([]byte, error)
	// Close lets the archive go once the package is judged.
	Close()
	// Remove takes the folder away, if it is still the one that Begin made.
	Remove() error
}
