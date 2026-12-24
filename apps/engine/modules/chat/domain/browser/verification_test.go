package browser

import (
	"testing"

	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func conversationSelection() domainselection.Selection {
	return domainselection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "high"}
}

func TestSendVerificationMustEchoTheExactRequest(t *testing.T) {
	selection := conversationSelection()
	required := domainselection.RequiredControls{Model: true}
	request := VerifySendRequest{Requested: selection, Required: required, Binding: Binding{ViewID: "view"}, PreviousUserTurnID: "user", PreviousReplyID: "reply", IntentDigest: "digest"}
	exact := func() *SendVerification {
		return &SendVerification{Binding: request.Binding, Pinned: selection, Required: required, Observed: domainselection.Facts{Model: domainselection.ControlFact{Value: "model", Literal: "Model", Source: domainselection.FactPublicControl}, ObservedAtMillis: 1}, PreviousUserTurnID: "user", PreviousReplyID: "reply", IntentDigest: "digest", EvidenceID: "evidence"}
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
