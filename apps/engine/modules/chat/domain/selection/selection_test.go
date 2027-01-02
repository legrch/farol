package selection

import (
	"strings"
	"testing"
)

func conversationSelection() Selection {
	return Selection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountID: "account",
		ModelID:   "model",
		Effort:    "high",
	}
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

func TestModelResolutionIsAbsentOrExact(t *testing.T) {
	selection := conversationSelection()
	selection.Mode = "standard"
	proof := ModelResolution{
		RequestedAlias:    "alias",
		RequestedExecutor: "farol",
		RequestedEffort:   "high",
		RequestedMode:     "standard",
		Resolved:          selection,
		ConfigSHA256:      strings.Repeat("a", 64),
		TranslationID:     "translation",
	}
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
