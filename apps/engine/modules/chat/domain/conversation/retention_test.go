package conversation

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func retainedFixture() Retained {
	s := selection.Selection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountID: "account",
		ModelID:   "model",
		Effort:    "low",
	}
	f := selection.Facts{
		Model: selection.ControlFact{
			Value:   "model",
			Literal: "Model",
			Source:  selection.FactPublicControl,
		},
		ObservedAtMillis: 1,
	}.Projection()
	return Retained{
		ProviderConversationID: "conversation",
		ProviderUserTurnID:     "user",
		ProviderReplyID:        "reply",
		Requested:              s,
		Observed:               f,
		Complete:               true,
		Evidence: selection.Evidence{
			Requested:         s,
			Admitted:          s,
			Observed:          f,
			ResolutionSource:  "unknown",
			AdmissionSource:   "chat-policy",
			ObservationSource: "field-facts",
			PinnedSource:      "configured-pinned-scope",
			EvidenceID:        "evidence",
		},
	}
}

func TestRetainedConversationRejectsUnboundedOrContradictoryHistory(t *testing.T) {
	result := turn.Result{
		ID:      "result",
		Outcome: turn.Completed,
		Code:    "COMPLETED",
	}
	if !retainedFixture().Valid(result, []byte("answer")) {
		t.Fatal("valid historical delivery refused")
	}
	for name, change := range map[string]func(*Retained){
		"incomplete":              func(r *Retained) { r.Complete = false },
		"missing-conversation":    func(r *Retained) { r.ProviderConversationID = "" },
		"missing-user":            func(r *Retained) { r.ProviderUserTurnID = "" },
		"missing-reply":           func(r *Retained) { r.ProviderReplyID = "" },
		"long-id":                 func(r *Retained) { r.ProviderReplyID = strings.Repeat("x", 121) },
		"private-id":              func(r *Retained) { r.ProviderUserTurnID = "private prose" },
		"selection":               func(r *Retained) { r.Requested.AccountID = "other" },
		"observed":                func(r *Retained) { r.Observed.Model.Value = "other" },
		"unpinned-scope":          func(r *Retained) { r.Evidence.PinnedSource = "provider-verified" },
		"invented-resolution":     func(r *Retained) { r.Evidence.ResolutionSource = "configured" },
		"invented-admission":      func(r *Retained) { r.Evidence.AdmissionSource = "provider-verified" },
		"missing-evidence":        func(r *Retained) { r.Evidence.EvidenceID = "" },
		"unknown-fact-with-value": func(r *Retained) { r.Observed.Model.Source = selection.FactUnknown; r.Evidence.Observed = r.Observed },
		"long-literal": func(r *Retained) {
			r.Observed.Model.Literal = strings.Repeat("x", 257)
			r.Evidence.Observed = r.Observed
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := retainedFixture()
			change(&r)
			if r.Valid(result, []byte("answer")) {
				t.Fatal("invalid envelope accepted")
			}
		})
	}
	if retainedFixture().Valid(result, []byte{255}) {
		t.Fatal("invalid conversation UTF-8 accepted")
	}
	if !(Retained{}).Valid(result, []byte{0, 255}) {
		t.Fatal("generic byte semantics changed")
	}
}

func TestRetainedConversationKnownNotSentHasNoInventedIdentity(t *testing.T) {
	r := retainedFixture()
	r.Complete = false
	r.ProviderConversationID, r.ProviderUserTurnID, r.ProviderReplyID = "", "", ""
	result := turn.Result{
		ID:      "result",
		Outcome: turn.Failed,
		Code:    "SEND_NOT_SENT",
	}
	if !r.Valid(result, nil) {
		t.Fatal("verified not-sent metadata refused")
	}
	r.Evidence = selection.Evidence{
		Requested:         r.Requested,
		ResolutionSource:  "unknown",
		AdmissionSource:   "unknown",
		ObservationSource: "unknown",
		PinnedSource:      "configured-pinned-scope",
		Observed:          (selection.Facts{}).Projection(),
	}
	r.Observed = r.Evidence.Observed
	if !r.Valid(result, nil) {
		t.Fatal("unverified historical metadata refused")
	}
	r.ProviderReplyID = "invented"
	if r.Valid(result, nil) {
		t.Fatal("reply without a user accepted")
	}
}
