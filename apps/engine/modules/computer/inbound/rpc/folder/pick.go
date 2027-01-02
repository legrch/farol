package folder

import (
	"context"

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var picking = invocation.Call[wire.FolderPickRequest, *computer.FolderPickAnswer]{
	Response: "FolderPickAnswer",
}

// Pick keeps what the owner picked.
func (s *Server) Pick(ctx context.Context, in *computer.FolderPickRequest) (*computer.FolderPickAnswer, error) {
	result, err := s.approved.Pick(ctx, foldercap.PickCommand{Picked: picked(in.GetPicked())})
	if err != nil {
		return nil, err
	}
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	return &computer.FolderPickAnswer{
		Status:      statuses[result.Status],
		Code:        optional(result.Code),
		State:       state,
		SelectionId: optional(result.SelectionID),
		DisplayPath: optional(result.DisplayPath),
	}, nil
}

func picked(in *computer.FolderPicked) folder.Picked {
	out := folder.Picked{
		Answer: folder.PickAnswer(in.GetAnswer()),
		Root:   in.GetRoot(),
		Label:  in.GetLabel(),
	}
	if measured := in.GetIdentity(); measured != nil {
		out.Identity = authority.RootIdentity{
			Device: measured.GetDevice(),
			Inode:  measured.GetInode(),
		}
	}
	return out
}
