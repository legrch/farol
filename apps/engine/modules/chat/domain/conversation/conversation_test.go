package conversation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func conversationSelection() selection.Selection {
	return selection.Selection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountID: "account",
		ModelID:   "model",
		Effort:    "high",
	}
}

func TestOwnedConversationNeverBecomesANewOne(t *testing.T) {
	chosen := conversationSelection()
	fresh := Target{
		Mode:      NewSaved,
		Selection: chosen,
		Required:  selection.RequiredControls{Model: true},
	}
	previous := turn.TurnBinding{
		OperationID:    "one",
		TurnID:         "prior",
		TurnGeneration: 1,
	}
	next := Input{
		Binding: turn.TurnBinding{
			OperationID:    "two",
			TurnID:         "next",
			TurnGeneration: 2,
		},
		Selection: chosen,
		Required:  fresh.Required,
	}
	owned := next.After("conversation", "user", "reply")
	if !next.Follows(previous, fresh) || owned.ConversationID != "conversation" || owned.PreviousUserTurnID != "user" || owned.PreviousReplyID != "reply" {
		t.Fatal("lost the predecessor")
	}
	crossed := next
	crossed.Selection.AccountID = "another"
	if crossed.Follows(previous, fresh) {
		t.Fatal("changed account followed")
	}
	next.Binding.TurnID = previous.TurnID
	if next.Follows(previous, fresh) {
		t.Fatal("reused the immediate predecessor")
	}
	if !fresh.Valid() || !owned.Valid() {
		t.Fatal("canonical target refused")
	}
	for name, target := range map[string]Target{
		"new with id":      func() Target { v := fresh; v.ConversationID = "conversation"; return v }(),
		"new with user":    func() Target { v := fresh; v.PreviousUserTurnID = "user"; return v }(),
		"new with reply":   func() Target { v := fresh; v.PreviousReplyID = "reply"; return v }(),
		"owned without id": func() Target { v := owned; v.ConversationID = ""; return v }(),
		"owned without user": func() Target {
			v := owned
			v.PreviousUserTurnID = ""
			return v
		}(),
		"owned without reply": func() Target { v := owned; v.PreviousReplyID = ""; return v }(),
		"unknown mode":        func() Target { v := fresh; v.Mode = ""; return v }(),
		"no required model":   func() Target { v := fresh; v.Required.Model = false; return v }(),
	} {
		if target.Valid() {
			t.Error("unsafe target admitted:", name)
		}
	}
}
