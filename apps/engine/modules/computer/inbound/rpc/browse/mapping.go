package browse

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// text is a text that a message may hold.
func text(held string) string {
	return strings.ToValidUTF8(held, "\uFFFD")
}

func recordOf(in *computerv1.AuthorityPublication) identity.Publication {
	return identity.Publication{
		Fence:              in.GetFence(),
		StoreRevision:      in.GetStoreRevision(),
		SettingsRevision:   in.GetSettingsRevision(),
		Generation:         in.GetGeneration(),
		ApprovalDigest:     in.GetApprovalDigest(),
		PublishOperationID: in.GetPublishOperationId(),
	}
}

func root(path string, held authority.RootIdentity) *computerv1.SettingsRoot {
	return &computerv1.SettingsRoot{
		Path:   text(path),
		Device: text(held.Device),
		Inode:  text(held.Inode),
	}
}
