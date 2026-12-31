package browser

import (
	"reflect"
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

func TestEvidenceClaimsOnlyWhatWasResolvedAndVerified(t *testing.T) {
	requested := conversationSelection()
	resolution := domainselection.ModelResolution{TranslationID: "translation"}
	facts := domainselection.Facts{Model: domainselection.ControlFact{Value: "model", Literal: "Model", Source: domainselection.FactPublicControl}, ObservedAtMillis: 1}
	unknown := domainselection.Evidence{Requested: requested, ResolutionSource: "unknown", AdmissionSource: "unknown", ObservationSource: "unknown", PinnedSource: "configured-pinned-scope", Observed: (domainselection.Facts{}).Projection()}
	resolved := unknown
	resolved.Resolution, resolved.ResolutionSource = resolution, "configured"
	verified := resolved
	verified.Admitted, verified.AdmissionSource = requested, "chat-policy"
	verified.Observed, verified.ObservationSource, verified.EvidenceID = facts.Projection(), "field-facts", "evidence"
	for name, c := range map[string]struct {
		verification SendVerification
		resolution   domainselection.ModelResolution
		want         domainselection.Evidence
	}{
		"nothing":  {SendVerification{}, domainselection.ModelResolution{}, unknown},
		"resolved": {SendVerification{Observed: facts}, resolution, resolved},
		"verified": {SendVerification{Observed: facts, EvidenceID: "evidence"}, resolution, verified},
	} {
		if got := c.verification.Evidence(requested, c.resolution); !reflect.DeepEqual(got, c.want) {
			t.Error(name, got)
		}
	}
}
