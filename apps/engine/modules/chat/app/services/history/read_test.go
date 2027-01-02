package history

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestHistoryReadListsAndReturnsOriginalResultWithoutUsingExecutionProof(t *testing.T) {
	r, store, _, results, next := historyFixture(t)
	ctx := context.Background()
	if err := next.WithRetirement(ctx, func(*journal.RetirementReceipt) error { return nil }); err != nil {
		t.Fatal(err)
	}
	page, err := r.ListAnswers(ctx, ListAnswersQuery{})
	if err != nil || page == nil || page.Total != 1 || len(page.Entries) != 1 || queryOf(page.Entries[0]) != historyKey() || results.reads != 0 {
		t.Fatal("listing did not preserve bounded original reference", err)
	}
	for n := 0; n < 2; n++ {
		got, err := r.ReadAnswer(ctx, queryOf(page.Entries[0]))
		if err != nil || got == nil || got.Result.Binding != results.want.Binding || got.Result.Text != string(results.value.Payload) || got.Result.Requested != results.value.Conversation.Requested || got.Result.Observed != results.value.Conversation.Observed || got.Result.Evidence != results.value.Conversation.Evidence || got.Result.ProviderUserTurnID != "provider-user" || got.Result.ProviderReplyID != "provider-reply" || got.Result.Phase != "delivered" || !got.Result.Complete || !got.Result.Acknowledged {
			t.Fatal("exact historical result missing", err)
		}
		got.Result.Text = "changed returned value"
	}
	if store.calls != 4 || results.reads != 2 {
		t.Fatal("read/list published new work")
	}
	if err := next.WithRetirement(ctx, func(*journal.RetirementReceipt) error { return nil }); err == nil {
		t.Fatal("history reset execution proof")
	}
	page, err = r.ListAnswers(ctx, ListAnswersQuery{Offset: 1})
	if err != nil || page.Entries == nil || len(page.Entries) != 0 {
		t.Fatal("end page", err)
	}
}

func TestHistoryReadRefusesCrossedOriginBeforeResultIO(t *testing.T) {
	for name, mutate := range map[string]func(*repoport.HistoryMatch){
		"anchor":              func(v *repoport.HistoryMatch) { v.Anchor.HeadDigest[0]++ },
		"owner":               func(v *repoport.HistoryMatch) { v.Turn.Binding.OwnerID = "other" },
		"operation":           func(v *repoport.HistoryMatch) { v.Turn.Binding.OperationID = "other" },
		"old-backend":         func(v *repoport.HistoryMatch) { v.Origin.Binding.BackendGeneration = "other" },
		"root":                func(v *repoport.HistoryMatch) { v.Origin.Binding.ChatRoot.Inode++ },
		"build":               func(v *repoport.HistoryMatch) { v.Origin.Binding.BuildID = "other" },
		"receipt":             func(v *repoport.HistoryMatch) { v.Origin.ReceiptDigest = [32]byte{} },
		"unacknowledged":      func(v *repoport.HistoryMatch) { v.Turn.AcknowledgedRevision = 0 },
		"unsettled":           func(v *repoport.HistoryMatch) { v.Turn.Quiescence.Confirmed = false },
		"current-backend":     func(v *repoport.HistoryMatch) { v.Origin.Binding.BackendGeneration = "generation-2" },
		"unreleased":          func(v *repoport.HistoryMatch) { v.Turn.ReleasedRevision = 0 },
		"incomplete":          func(v *repoport.HistoryMatch) { v.Turn.Snapshot.DeliveryAcknowledged = false },
		"missing-publication": func(v *repoport.HistoryMatch) { v.Turn.ResultPublication = journal.ResultPublication{} },
	} {
		t.Run(name, func(t *testing.T) {
			r, s, _, results, _ := historyFixture(t)
			mutate(&s.match)
			got, err := r.ReadAnswer(context.Background(), historyKey())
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
			got, err := r.ReadAnswer(ctx, historyKey())
			if err == nil || got != nil {
				t.Fatal("invalid retained result disclosed")
			}
		})
	}
}

func queryOf(entry Entry) ReadAnswerQuery {
	return ReadAnswerQuery{
		BackendGeneration: entry.Binding.BackendGeneration,
		OperationID:       entry.Binding.OperationID,
	}
}
