package browse

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/gen/computer/v1"
)

// text is a text that a message may hold.
func text(held string) string {
	return strings.ToValidUTF8(held, "\uFFFD")
}

func recordOf(in *computer.AuthorityPublication) identity.Publication {
	return identity.Publication{
		Fence:              in.GetFence(),
		StoreRevision:      in.GetStoreRevision(),
		SettingsRevision:   in.GetSettingsRevision(),
		Generation:         in.GetGeneration(),
		ApprovalDigest:     in.GetApprovalDigest(),
		PublishOperationID: in.GetPublishOperationId(),
	}
}

func root(path string, held authority.RootIdentity) *computer.SettingsRoot {
	return &computer.SettingsRoot{
		Path:   text(path),
		Device: text(held.Device),
		Inode:  text(held.Inode),
	}
}
