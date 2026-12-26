// Package download brings one archive into the private folder of its stage, and
// gives a kept one up. It asks once: an ended download is never asked again here.
package download

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

const chunkBytes = 64 * 1024

// Service downloads archives.
type Service struct {
	source client.ArchiveSource
	stage  client.ArchiveStage
}

// New composes the service.
func New(source client.ArchiveSource, stage client.ArchiveStage) *Service {
	return &Service{source: source, stage: stage}
}

// DownloadCommand names the archive, what it has to be, and the private
// directory of this download alone. Progress is told the bytes written so far.
type DownloadCommand struct {
	Root, URL string
	Archive   download.Archive
	Progress  func(received int64)
}

// DownloadResult is the file that holds exactly the archive, durable on disk.
type DownloadResult struct{ Handle string }

// Download returns the archive or a *download.Failure. After a failure the file
// it had made stays in its folder, empty; when that could not be established the
// failure is unknown.
func (s *Service) Download(ctx context.Context, command DownloadCommand) (*DownloadResult, error) {
	if !command.Archive.Valid() {
		return nil, download.Refuse(selection.NetworkFailure, download.ReasonAddress)
	}
	body, err := s.source.Open(ctx, command.URL, command.Archive.Size)
	if err != nil {
		return nil, err
	}
	// The body is only read: its bytes are judged, not its close.
	defer func() { _ = body.Close() }()
	return save(ctx, body, s.stage, command)
}

func save(ctx context.Context, body client.ArchiveBody, stage interface {
	Create(string) (client.ArchiveFile, error)
}, command DownloadCommand) (*DownloadResult, error) {
	file, err := stage.Create(command.Root)
	if err != nil {
		return nil, err
	}
	if err := receive(ctx, body, file, command); err != nil {
		if emptied := file.Empty(); emptied != nil {
			return nil, emptied
		}
		return nil, err
	}
	handle, err := file.Keep()
	if err != nil {
		return nil, err
	}
	return &DownloadResult{Handle: handle}, nil
}

func receive(ctx context.Context, body client.ArchiveBody, file client.ArchiveFile, command DownloadCommand) error {
	buffer := make([]byte, chunkBytes)
	for {
		count, whole, err := body.Read(buffer)
		if count > 0 {
			if _, failed := file.Write(buffer[:count]); failed != nil {
				return failed
			}
			if command.Progress != nil {
				command.Progress(file.Got().Size)
			}
		}
		if err != nil {
			return err
		}
		if whole {
			break
		}
	}
	if ctx.Err() != nil {
		return download.Refuse(selection.Interrupted, download.ReasonCancelled)
	}
	if mismatch := command.Archive.Mismatch(file.Got()); mismatch != nil {
		return mismatch
	}
	return file.Sync()
}

// ReclaimCommand names a kept archive that is no longer needed.
type ReclaimCommand struct {
	Root, Handle string
	Archive      download.Archive
}

// ReclaimResult is empty: the file holds no bytes any more.
type ReclaimResult struct{}

// Reclaim empties a kept archive that is exactly the one named; any other file
// is refused and left as it is.
func (s *Service) Reclaim(_ context.Context, command ReclaimCommand) (*ReclaimResult, error) {
	if !command.Archive.Valid() {
		return nil, download.Refuse(selection.PackageMismatch, download.ReasonHandle)
	}
	if err := s.stage.Reclaim(command.Root, command.Handle, command.Archive); err != nil {
		return nil, err
	}
	return &ReclaimResult{}, nil
}

// Archives is the download as the owner of an update asks for it.
type Archives struct{ Service *Service }

var _ capability.DeliveryArchives = Archives{}

// Bring downloads the archive into folder and names it.
func (a Archives) Bring(ctx context.Context, folder, url string, archive download.Archive, received func(int64)) (string, error) {
	got, err := a.Service.Download(ctx, DownloadCommand{Root: folder, URL: url, Archive: archive, Progress: received})
	if err != nil {
		return "", err
	}
	return got.Handle, nil
}

// GiveUp empties a kept archive.
func (a Archives) GiveUp(ctx context.Context, folder, handle string, archive download.Archive) error {
	_, err := a.Service.Reclaim(ctx, ReclaimCommand{Root: folder, Handle: handle, Archive: archive})
	return err
}
