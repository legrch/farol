//go:build darwin || linux

package conversation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

func TestHistoryMapsRetainedAncestorsAndClassifiesRefusals(t *testing.T) {
	f := newRetainedFixture(t)
	ctx := context.Background()
	page, err := f.history.List(ctx, 0)
	if err != nil || page.Offset != 0 || page.Total != 1 || len(page.Entries) != 1 {
		t.Fatalf("page=%+v %v", page, err)
	}
	entry := page.Entries[0]
	if entry.Key.BackendGeneration == "" || entry.Key.OperationID == "" || entry.ResultID == "" || entry.ConversationID != "conversation" || entry.Binding.OperationID != entry.Key.OperationID || entry.Binding.BackendGeneration != entry.Key.BackendGeneration {
		t.Fatalf("entry=%+v", entry)
	}
	result, err := f.history.Read(ctx, entry.Key)
	if err != nil || result.ResultID != entry.ResultID || result.ConversationID != entry.ConversationID || result.Text != "<answer>\nline two" || result.Binding != entry.Binding {
		t.Fatalf("result=%+v %v", result, err)
	}
	refused := func(name string, err error, code string) {
		t.Helper()
		var classified *conversation.Failure
		if !errors.As(err, &classified) || classified.Code != code || classified.Source != "chat-history" || classified.Retry != "never" {
			t.Fatalf("%s: %+v", name, err)
		}
	}
	for name, history := range map[string]*conversation.History{"nil": nil, "no reader": conversation.NewHistory(nil)} {
		p, listErr := history.List(ctx, 0)
		r, readErr := history.Read(ctx, entry.Key)
		if p != nil || r != nil {
			t.Fatalf("%s history answered", name)
		}
		refused(name+" list", listErr, string(handoff.Refused))
		refused(name+" read", readErr, string(handoff.Refused))
	}
	missing := entry.Key
	missing.OperationID = "absent"
	r, err := f.history.Read(ctx, missing)
	if r != nil {
		t.Fatal("unknown key answered")
	}
	refused("unknown key", err, string(handoff.Refused))
}

func TestHistoryRefusesTypedNilReaderLikeAMissingOne(t *testing.T) {
	var missing *handoff.HistoryReader
	history, ctx := conversation.NewHistory(missing), context.Background()
	page, listErr := history.List(ctx, 0)
	result, readErr := history.Read(ctx, conversation.HistoryKey{BackendGeneration: "backend", OperationID: "operation"})
	f := newRetainedFixture(t)
	handle, continueErr := f.facade.ContinueRetainedAuthorized(ctx, history, "conversation", f.input, retainedGuard)
	if page != nil || result != nil || handle != nil {
		t.Fatal("typed nil reader answered")
	}
	for name, err := range map[string]error{"list": listErr, "read": readErr, "continue": continueErr} {
		var failure *conversation.Failure
		if !errors.As(err, &failure) || failure.Code != string(handoff.Refused) || failure.Source != "chat-history" {
			t.Fatal(name, err)
		}
	}
}
