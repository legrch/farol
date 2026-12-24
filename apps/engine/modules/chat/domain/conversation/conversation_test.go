package conversation

import (
	"testing"

	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func conversationSelection() domainselection.Selection {
	return domainselection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "high"}
}

func TestOwnedConversationNeverBecomesANewOne(t *testing.T) {
	selection := conversationSelection()
	fresh := Target{Mode: NewSaved, Selection: selection, Required: domainselection.RequiredControls{Model: true}}
	owned := fresh
	owned.Mode, owned.ConversationID, owned.PreviousUserTurnID, owned.PreviousReplyID = OwnedSaved, "conversation", "user", "reply"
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
