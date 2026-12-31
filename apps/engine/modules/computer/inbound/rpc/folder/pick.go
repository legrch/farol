package folder

import (
	"context"

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var picking = invocation.Call[wire.FolderPickRequest, *computerv1.FolderPickAnswer]{
	Request: "FolderPickRequest", Response: "FolderPickAnswer", Ended: ended[wire.FolderPickRequest],
}

// Pick keeps what the owner picked.
func (s *Server) Pick(ctx context.Context, in *computerv1.FolderPickRequest) (*computerv1.FolderPickAnswer, error) {
	result, err := s.approved.Pick(ctx, foldercap.PickCommand{Facts: s.admitted.Facts(), Picked: picked(in.GetPicked())})
	if err != nil {
		return nil, err
	}
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	return &computerv1.FolderPickAnswer{Status: statuses[result.Status], Code: optional(result.Code), State: state,
		SelectionId: optional(result.SelectionID), DisplayPath: optional(result.DisplayPath)}, nil
}

func picked(in *computerv1.FolderPicked) rules.Picked {
	out := rules.Picked{Answer: rules.PickAnswer(in.GetAnswer()), Root: in.GetRoot(), Label: in.GetLabel()}
	if measured := in.GetIdentity(); measured != nil {
		out.Identity = authority.RootIdentity{Device: measured.GetDevice(), Inode: measured.GetInode()}
	}
	return out
}
