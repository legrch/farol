package recovery

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// acknowledgementRecord is the desktop wire's retirement acknowledgement. It has
// the application value's fields in its order, so the conversion between them
// stops compiling when the two differ.
type acknowledgementRecord struct {
	HandoffID     string `json:"handoffId"`
	ReceiptDigest string `json:"receiptDigest"`
	AckDigest     string `json:"ackDigest"`
}

// inspectionRecord is the prepared inspection's line.
type inspectionRecord struct {
	Schema          string                `json:"schema"`
	ObserverBuildID string                `json:"observerBuildId"`
	ProfileID       string                `json:"profileId"`
	Publication     handoff.Publication   `json:"publication"`
	Acknowledgement acknowledgementRecord `json:"acknowledgement"`
	LifecycleSHA    string                `json:"lifecycleSHA"`
	ArchiveDigest   string                `json:"archiveInventoryDigest"`
	NewChatRoot     journal.Root          `json:"newChatRoot"`
}

// EncodeInspection writes one prepared inspection as the command reports it,
// without the line's newline.
func EncodeInspection(v domainrecovery.PreparedEmptyInspection) ([]byte, error) {
	return json.Marshal(inspectionRecord{
		Schema: v.Schema, ObserverBuildID: v.ObserverBuildID, ProfileID: v.ProfileID, Publication: v.Publication,
		Acknowledgement: acknowledgementRecord(v.Acknowledgement),
		LifecycleSHA:    v.LifecycleSHA, ArchiveDigest: v.ArchiveDigest, NewChatRoot: v.NewChatRoot,
	})
}
