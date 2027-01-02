package browser

import (
	"reflect"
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

func TestSendVerificationMustEchoTheExactRequest(t *testing.T) {
	chosen := conversationSelection()
	required := selection.RequiredControls{Model: true}
	request := VerifySendCommand{
		Requested:          chosen,
		Required:           required,
		Binding:            turn.Binding{Document: turn.Document{ViewID: "view"}},
		PreviousUserTurnID: "user",
		PreviousReplyID:    "reply",
		IntentDigest:       "digest",
	}
	exact := func() *SendVerification {
		return &SendVerification{
			Binding:  request.Binding,
			Pinned:   chosen,
			Required: required,
			Observed: selection.Facts{
				Model: selection.ControlFact{
					Value:   "model",
					Literal: "Model",
					Source:  selection.FactPublicControl,
				},
				ObservedAtMillis: 1,
			},
			PreviousUserTurnID: "user",
			PreviousReplyID:    "reply",
			IntentDigest:       "digest",
			EvidenceID:         "evidence",
		}
	}
	if !ValidVerification(request, exact()) || ValidVerification(request, nil) {
		t.Fatal("exact witness refused or absent witness admitted")
	}
	for name, change := range map[string]func(*SendVerification){
		"binding":  func(p *SendVerification) { p.Binding.Document.ViewID = "other" },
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
	resolution := selection.ModelResolution{TranslationID: "translation"}
	facts := selection.Facts{
		Model: selection.ControlFact{
			Value:   "model",
			Literal: "Model",
			Source:  selection.FactPublicControl,
		},
		ObservedAtMillis: 1,
	}
	unknown := selection.Evidence{
		Requested:         requested,
		ResolutionSource:  "unknown",
		AdmissionSource:   "unknown",
		ObservationSource: "unknown",
		PinnedSource:      "configured-pinned-scope",
		Observed:          (selection.Facts{}).Projection(),
	}
	resolved := unknown
	resolved.Resolution, resolved.ResolutionSource = resolution, "configured"
	verified := resolved
	verified.Admitted, verified.AdmissionSource = requested, "chat-policy"
	verified.Observed, verified.ObservationSource, verified.EvidenceID = facts.Projection(), "field-facts", "evidence"
	for name, c := range map[string]struct {
		verification SendVerification
		resolution   selection.ModelResolution
		want         selection.Evidence
	}{
		"nothing":  {SendVerification{}, selection.ModelResolution{}, unknown},
		"resolved": {SendVerification{Observed: facts}, resolution, resolved},
		"verified": {SendVerification{
			Observed:   facts,
			EvidenceID: "evidence",
		}, resolution, verified},
	} {
		if got := c.verification.Evidence(requested, c.resolution); !reflect.DeepEqual(got, c.want) {
			t.Error(name, got)
		}
	}
}
