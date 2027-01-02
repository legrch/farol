package workspace

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type ReadQuery struct {
	Expected authority.Binding

	WorkspaceID  string
	RelativePath string
	Range        *workspace.Range
}

type ReadResult struct {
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

func (service *Service) Read(ctx context.Context, q ReadQuery) (*ReadResult, error) {
	s, err := service.take(ctx, q.Expected, authority.Read)
	if err != nil {
		return nil, err
	}
	return s.read(ctx, q)
}
