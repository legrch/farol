package browse

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// text is a text that a message may hold.
func text(held string) string { return strings.ToValidUTF8(held, "\uFFFD") }

func publication(in *computerv1.AuthorityPublication) connector.Publication {
	return connector.Publication{Fence: in.GetFence(), StoreRevision: in.GetStoreRevision(), SettingsRevision: in.GetSettingsRevision(),
		Generation: in.GetGeneration(), ApprovalDigest: in.GetApprovalDigest(), PublishOperationID: in.GetPublishOperationId()}
}

func root(held port.Root) *computerv1.SettingsRoot {
	return &computerv1.SettingsRoot{Path: text(held.Path), Device: text(held.Device), Inode: text(held.Inode)}
}
