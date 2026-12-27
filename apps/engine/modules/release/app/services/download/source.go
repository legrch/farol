package download

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Local imports one selected archive into an already reserved private folder.
type Local struct{ stage client.LocalArchiveStage }

func NewLocal(stage client.LocalArchiveStage) *Local { return &Local{stage: stage} }

type ImportCommand struct {
	Root, Path string
	Archive    download.Archive
}

type ImportResult struct{ Handle string }

// Import keeps the source pinned through readback of the private copy.
func (s *Local) Import(ctx context.Context, command ImportCommand) (result *ImportResult, err error) {
	if command.Path == "" || command.Root == "" || !command.Archive.Valid() {
		return nil, download.Refuse(selection.PackageMismatch, download.ReasonHandle)
	}
	if ctx.Err() != nil {
		return nil, download.Refuse(selection.Interrupted, download.ReasonCancelled)
	}
	body, err := s.stage.OpenLocal(ctx, command.Path, command.Archive.Size)
	if err != nil {
		return nil, err
	}
	defer func() {
		if body.Close() != nil {
			result, err = nil, download.Uncertain(download.ReasonCleanup)
		}
	}()
	kept, err := save(ctx, body, s.stage, DownloadCommand{Root: command.Root, Archive: command.Archive})
	if err != nil {
		return nil, err
	}
	if kept.Handle == "" || s.stage.Recheck(ctx, command.Root, kept.Handle, command.Archive) != nil || ctx.Err() != nil {
		return nil, download.Uncertain(download.ReasonCleanup)
	}
	return &ImportResult{Handle: kept.Handle}, nil
}

// BringLocal adapts an import to the archive consumer in delivery.
func (s *Local) BringLocal(ctx context.Context, folder, path string, archive download.Archive) (string, error) {
	result, err := s.Import(ctx, ImportCommand{Root: folder, Path: path, Archive: archive})
	if err != nil {
		return "", err
	}
	return result.Handle, nil
}
