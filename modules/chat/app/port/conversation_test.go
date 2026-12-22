package port

import (
	"strings"
	"testing"
)

func conversationSelection() Selection {
	return Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "high"}
}

func TestSelectionValidityPinsTheStableRouteAndConnectorPair(t *testing.T) {
	tools := conversationSelection()
	tools.ToolsEnabled, tools.ConnectorID, tools.ConnectorGrantID = true, "connector", "grant"
	if !conversationSelection().Valid() || !tools.Valid() {
		t.Fatal("canonical selection refused")
	}
	for name, change := range map[string]func(*Selection){
		"provider":        func(s *Selection) { s.Provider = "openai" },
		"alias":           func(s *Selection) { s.Alias = "other" },
		"account":         func(s *Selection) { s.AccountID = "" },
		"model":           func(s *Selection) { s.ModelID = "" },
		"no effort":       func(s *Selection) { s.Effort = "" },
		"long effort":     func(s *Selection) { s.Effort = strings.Repeat("a", 41) },
		"effort grammar":  func(s *Selection) { s.Effort = "high effort" },
		"mode":            func(s *Selection) { s.Mode = "turbo" },
		"stray connector": func(s *Selection) { s.ConnectorID = "connector" },
		"stray grant":     func(s *Selection) { s.ConnectorGrantID = "grant" },
		"tools unbound":   func(s *Selection) { s.ToolsEnabled = true },
	} {
		s := conversationSelection()
		change(&s)
		if s.Valid() {
			t.Error("unsafe selection admitted:", name)
		}
	}
}

func TestOwnedConversationNeverBecomesANewOne(t *testing.T) {
	selection := conversationSelection()
	fresh := ConversationTarget{Mode: NewSaved, Selection: selection, Required: RequiredControls{Model: true}}
	owned := fresh
	owned.Mode, owned.ConversationID, owned.PreviousUserTurnID, owned.PreviousReplyID = OwnedSaved, "conversation", "user", "reply"
	if !fresh.Valid() || !owned.Valid() {
		t.Fatal("canonical target refused")
	}
	for name, target := range map[string]ConversationTarget{
		"new with id":      func() ConversationTarget { v := fresh; v.ConversationID = "conversation"; return v }(),
		"new with user":    func() ConversationTarget { v := fresh; v.PreviousUserTurnID = "user"; return v }(),
		"new with reply":   func() ConversationTarget { v := fresh; v.PreviousReplyID = "reply"; return v }(),
		"owned without id": func() ConversationTarget { v := owned; v.ConversationID = ""; return v }(),
		"owned without user": func() ConversationTarget {
			v := owned
			v.PreviousUserTurnID = ""
			return v
		}(),
		"owned without reply": func() ConversationTarget { v := owned; v.PreviousReplyID = ""; return v }(),
		"unknown mode":        func() ConversationTarget { v := fresh; v.Mode = ""; return v }(),
		"no required model":   func() ConversationTarget { v := fresh; v.Required.Model = false; return v }(),
	} {
		if target.Valid() {
			t.Error("unsafe target admitted:", name)
		}
	}
}

func TestModelResolutionIsAbsentOrExact(t *testing.T) {
	selection := conversationSelection()
	selection.Mode = "standard"
	proof := ModelResolution{RequestedAlias: "alias", RequestedExecutor: "farol", RequestedEffort: "high", RequestedMode: "standard", Resolved: selection, ConfigSHA256: strings.Repeat("a", 64), TranslationID: "translation"}
	if !(ModelResolution{}).Valid(selection) || !proof.Valid(selection) {
		t.Fatal("absent or exact resolution refused")
	}
	for name, change := range map[string]func(*ModelResolution){
		"alias":       func(r *ModelResolution) { r.RequestedAlias = "" },
		"executor":    func(r *ModelResolution) { r.RequestedExecutor = "" },
		"resolved":    func(r *ModelResolution) { r.Resolved.ModelID = "other" },
		"translation": func(r *ModelResolution) { r.TranslationID = "" },
		"digest size": func(r *ModelResolution) { r.ConfigSHA256 = "a" },
		"digest case": func(r *ModelResolution) { r.ConfigSHA256 = strings.Repeat("A", 64) },
		"effort":      func(r *ModelResolution) { r.RequestedEffort = "not opaque" },
		"mode":        func(r *ModelResolution) { r.RequestedMode = "pro" },
	} {
		r := proof
		change(&r)
		if r.Valid(selection) {
			t.Error("unsafe resolution admitted:", name)
		}
	}
}

func TestSendVerificationMustEchoTheExactRequest(t *testing.T) {
	selection := conversationSelection()
	required := RequiredControls{Model: true}
	request := VerifySendRequest{Requested: selection, Required: required, Binding: BrowserBinding{ViewID: "view"}, PreviousUserTurnID: "user", PreviousReplyID: "reply", IntentDigest: "digest"}
	exact := func() *SendVerification {
		return &SendVerification{Binding: request.Binding, Pinned: selection, Required: required, Observed: SelectionFacts{Model: ControlFact{Value: "model", Literal: "Model", Source: FactPublicControl}, ObservedAtMillis: 1}, PreviousUserTurnID: "user", PreviousReplyID: "reply", IntentDigest: "digest", EvidenceID: "evidence"}
	}
	if !ValidVerification(request, exact()) || ValidVerification(request, nil) {
		t.Fatal("exact witness refused or absent witness admitted")
	}
	for name, change := range map[string]func(*SendVerification){
		"binding":  func(p *SendVerification) { p.Binding.ViewID = "other" },
		"pinned":   func(p *SendVerification) { p.Pinned.AccountID = "other" },
		"required": func(p *SendVerification) { p.Required.Effort = true },
		"observed": func(p *SendVerification) { p.Observed.Model.Value = "other" },
		"user":     func(p *SendVerification) { p.PreviousUserTurnID = "other" },
		"reply":    func(p *SendVerification) { p.PreviousReplyID = "other" },
		"intent":   func(p *SendVerification) { p.IntentDigest = "other" },
		"evidence": func(p *SendVerification) { p.EvidenceID = "" },
	} {
		proof := exact()
		change(proof)
		if ValidVerification(request, proof) {
			t.Error("crossed witness admitted:", name)
		}
	}
}
