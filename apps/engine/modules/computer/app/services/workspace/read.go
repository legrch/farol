package workspace

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type ReadFileQuery struct {
	Expected authority.Binding

	WorkspaceID  string
	RelativePath string
	Range        *workspace.Range
}

type ReadFileResult struct {
	Text       string
	Bytes      uint64
	SHA256     string
	FileSHA256 string
	Page       *workspace.Page
	// Physical and ApprovedPhysical are the live roots this read opened;
	// internal, so one operation's phases stay on one directory tree.
	Physical         workspace.Root
	ApprovedPhysical workspace.Root
}

func (service *Service) ReadFile(ctx context.Context, q ReadFileQuery) (*ReadFileResult, error) {
	s, err := service.take(ctx, q.Expected, authority.Read)
	if err != nil {
		return nil, err
	}
	return s.read(ctx, q)
}
