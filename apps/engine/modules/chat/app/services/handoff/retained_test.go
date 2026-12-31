package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestHistoryReadRefusesCrossedOriginBeforeResultIO(t *testing.T) {
	for name, mutate := range map[string]func(*repo.HistoryMatch){
		"anchor":              func(v *repo.HistoryMatch) { v.Anchor.HeadDigest[0]++ },
		"owner":               func(v *repo.HistoryMatch) { v.Turn.Binding.OwnerID = "other" },
		"operation":           func(v *repo.HistoryMatch) { v.Turn.Binding.OperationID = "other" },
		"old-backend":         func(v *repo.HistoryMatch) { v.Origin.Binding.BackendGeneration = "other" },
		"root":                func(v *repo.HistoryMatch) { v.Origin.Binding.ChatRoot.Inode++ },
		"build":               func(v *repo.HistoryMatch) { v.Origin.Binding.BuildID = "other" },
		"receipt":             func(v *repo.HistoryMatch) { v.Origin.ReceiptDigest = [32]byte{} },
		"unacknowledged":      func(v *repo.HistoryMatch) { v.Turn.AcknowledgedRevision = 0 },
		"unsettled":           func(v *repo.HistoryMatch) { v.Turn.Quiescence.Confirmed = false },
		"current-backend":     func(v *repo.HistoryMatch) { v.Origin.Binding.BackendGeneration = "generation-2" },
		"unreleased":          func(v *repo.HistoryMatch) { v.Turn.ReleasedRevision = 0 },
		"incomplete":          func(v *repo.HistoryMatch) { v.Turn.Snapshot.DeliveryAcknowledged = false },
		"missing-publication": func(v *repo.HistoryMatch) { v.Turn.ResultPublication = journal.ResultPublication{} },
	} {
		t.Run(name, func(t *testing.T) {
			r, s, _, results, _ := historyFixture(t)
			mutate(&s.match)
			got, err := r.Read(context.Background(), historyKey())
			if err == nil || got != nil || results.reads != 0 {
				t.Fatal("crossed original history accepted", err)
			}
		})
	}
}

func TestHistoryReadRefusesBadRetainedPayloadAndLateCancellation(t *testing.T) {
	for _, fault := range []string{"nil", "error", "binding", "result", "metadata", "user", "reply", "incomplete", "evidence", "generic", "capacity", "utf8", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			r, _, _, results, _ := historyFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "nil", "error":
				results.fault = fault
			case "binding":
				results.value.Binding.OwnerID = "other"
			case "result":
				results.value.Result.ID = "other"
			case "metadata":
				results.value.Conversation.ProviderConversationID = "other"
			case "user":
				results.value.Conversation.ProviderUserTurnID = ""
			case "reply":
				results.value.Conversation.ProviderReplyID = ""
			case "incomplete":
				results.value.Conversation.Complete = false
			case "evidence":
				results.value.Conversation.Evidence.Observed.Model.Value = "crossed"
			case "generic":
				results.value.Conversation = conversation.Retained{}
			case "capacity":
				results.value.Payload = make([]byte, 8193)
			case "utf8":
				results.value.Payload = []byte{255}
			case "cancel":
				results.hook = cancel
			}
			got, err := r.Read(ctx, historyKey())
			if err == nil || got != nil {
				t.Fatal("invalid retained result disclosed")
			}
		})
	}
}
