package read

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// prepare is chat.readonly.prepare: the one call that names the picked file.
func prepare(owner Owner, mapping Mapping) desktop.Method {
	return effect("ChatReadonlyPrepare", func(ctx context.Context, operation string, body wire.ChatReadonlyPrepare) (any, error) {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(raw)
		p := body.Publication
		command := service.PrepareCommand{OperationID: operation, ID: body.OperationId, SessionID: body.SessionId, TurnID: body.TurnId,
			Workspace: body.WorkspaceId, Label: body.WorkspaceLabel, Path: body.RelativePath, Facts: mapping.Facts(body.Facts), Digest: hex.EncodeToString(digest[:]),
			Publication: peer.ReadPublication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationID: p.PublishOperationId}}
		if body.ShownId != nil {
			command.Shown = *body.ShownId
		}
		out, err := owner.Prepare(ctx, command)
		if err != nil {
			return nil, err
		}
		expires, _ := clock.Stamp(out.Until)
		return wire.ChatReadonlyPrepared{ExpiresAt: expires, Bytes: desktop.Decimal(out.Bytes), ContextCharacters: uint32(out.Characters)}, nil
	})
}

// discard is chat.readonly.discard.
func discard(owner Owner) desktop.Method {
	return effect("ChatReadonlyDiscard", func(ctx context.Context, _ string, body wire.ChatReadonlyDiscard) (any, error) {
		_, err := owner.Discard(ctx, service.DiscardCommand{ID: body.OperationId})
		return wire.Empty{}, err
	})
}
