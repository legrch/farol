package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestHistoryReadListsAndReturnsOriginalResultWithoutUsingExecutionProof(t *testing.T) {
	r, store, _, results, next := historyFixture(t)
	ctx := context.Background()
	if err := next.WithRetirement(ctx, func(*journal.RetirementReceipt) error { return nil }); err != nil {
		t.Fatal(err)
	}
	page, err := r.List(ctx, 0)
	if err != nil || page == nil || page.Total != 1 || len(page.Entries) != 1 || page.Entries[0].Key != historyKey() || results.reads != 0 {
		t.Fatal("listing did not preserve bounded original reference", err)
	}
	for n := 0; n < 2; n++ {
		got, err := r.Read(ctx, page.Entries[0].Key)
		if err != nil || got == nil || got.Binding != results.want.Binding || got.Text != string(results.value.Payload) || got.Requested != results.value.Conversation.Requested || got.Observed != results.value.Conversation.Observed || got.Evidence != results.value.Conversation.Evidence || got.ProviderUserTurnID != "provider-user" || got.ProviderReplyID != "provider-reply" || got.Phase != "delivered" || !got.Complete || !got.Acknowledged {
			t.Fatal("exact historical result missing", err)
		}
		got.Text = "changed returned value"
	}
	if store.calls != 4 || results.reads != 2 {
		t.Fatal("read/list published new work")
	}
	if err := next.WithRetirement(ctx, func(*journal.RetirementReceipt) error { return nil }); err == nil {
		t.Fatal("history reset execution proof")
	}
	page, err = r.List(ctx, 1)
	if err != nil || page.Entries == nil || len(page.Entries) != 0 {
		t.Fatal("end page", err)
	}
}
