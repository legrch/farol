package read

import (
	"context"

	"google.golang.org/protobuf/proto"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/invocation"
)

var preparing = invocation.Call[wire.ChatReadonlyPrepare, *chatv1.ReadPrepared]{
	Response: "ChatReadonlyPrepared",
}

// Prepare is the one call that names the picked file.
func (s *Server) Prepare(ctx context.Context, in *chatv1.ReadPrepare) (*chatv1.ReadPrepared, error) {
	operation, err := named(ctx)
	if err != nil {
		return nil, err
	}
	// The digest names what was asked for as long as this engine lives.
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(in)
	if err != nil {
		return nil, err
	}
	p := in.GetPublication()
	cmd := readsvc.PreparePreviewCommand{
		OperationID: operation,
		ID:          in.GetOperationId(),
		Shown:       in.GetShownId(),
		SessionID:   in.GetSessionId(),
		TurnID:      in.GetTurnId(),
		Workspace:   in.GetWorkspaceId(),
		Label:       in.GetWorkspaceLabel(),
		Path:        in.GetRelativePath(),
		Digest:      digest.Of(raw),
		Publication: read.Publication{
			Fence:              p.GetFence(),
			StoreRevision:      p.GetStoreRevision(),
			SettingsRevision:   p.GetSettingsRevision(),
			Generation:         p.GetGeneration(),
			ApprovalDigest:     p.GetApprovalDigest(),
			PublishOperationID: p.GetPublishOperationId(),
		},
	}
	s.mapping.Prepare(in.GetFacts(), &cmd)
	out, err := s.reads.PreparePreview(ctx, cmd)
	if err != nil {
		return nil, err
	}
	expires, _ := clock.Stamp(out.Until)
	return &chatv1.ReadPrepared{
		ExpiresAt:         expires,
		Bytes:             out.Bytes,
		ContextCharacters: uint32(out.Characters),
	}, nil
}
