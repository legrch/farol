package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// ReleaseReader makes the one request a search asks for. It never repeats one:
// whatever ended it is in the answer.
type ReleaseReader interface {
	Read(context.Context, selection.Read) selection.Answer
}

// ArchiveSource asks for an archive once. limit bounds its bytes. An error is a
// *download.Failure.
type ArchiveSource interface {
	Open(ctx context.Context, url string, limit int64) (ArchiveBody, error)
}

// ArchiveBody is an archive that arrives. Read says whole once the body ended as
// it was sent; an error is a *download.Failure. Both may come with last bytes.
type ArchiveBody interface {
	Read([]byte) (count int, whole bool, err error)
	Close() error
}

// ArchiveStage owns the private folder that archives are kept in. Every error
// is a *download.Failure. It never removes a file, and it never changes one that
// it cannot prove to be the archive meant.
type ArchiveStage interface {
	// Create makes a new empty file under the private directory root.
	Create(root string) (ArchiveFile, error)
	// Reclaim empties the kept file of that handle if it is exactly the archive.
	Reclaim(root, handle string, archive download.Archive) error
}

// LocalArchiveStage keeps the selected source open through readback.
type LocalArchiveStage interface {
	Create(root string) (ArchiveFile, error)
	OpenLocal(ctx context.Context, path string, size int64) (ArchiveBody, error)
	Recheck(ctx context.Context, root, handle string, archive download.Archive) error
}

// ArchiveFile is a file this process has just made. Exactly one of Keep and
// Empty ends it.
type ArchiveFile interface {
	Write([]byte) (int, error)
	// Got is what was written so far.
	Got() download.Archive
	// Sync makes the bytes durable.
	Sync() error
	// Keep closes the file and names it, if it is still the one in its folder.
	Keep() (handle string, err error)
	// Empty leaves the file in its folder with no bytes.
	Empty() error
}
