package exchange

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func toVerification(v browser.SendVerification) wire.BrowserVerification {
	return wire.BrowserVerification{
		Account:            toAccount(v.Account),
		Pinned:             toSelection(v.Pinned),
		Required:           toRequired(v.Required),
		Binding:            toBinding(v.Binding),
		Observed:           toFacts(v.Observed),
		PreviousUserTurnId: v.PreviousUserTurnID,
		PreviousReplyId:    v.PreviousReplyID,
		IntentDigest:       v.IntentDigest,
		EvidenceId:         v.EvidenceID,
	}
}

func fromVerification(v wire.BrowserVerification) browser.SendVerification {
	return browser.SendVerification{
		Account:            fromAccount(v.Account),
		Pinned:             fromSelection(v.Pinned),
		Required:           fromRequired(v.Required),
		Binding:            fromBinding(v.Binding),
		Observed:           fromFacts(v.Observed),
		PreviousUserTurnID: v.PreviousUserTurnId,
		PreviousReplyID:    v.PreviousReplyId,
		IntentDigest:       v.IntentDigest,
		EvidenceID:         v.EvidenceId,
	}
}

func toAccount(v approval.AccountObservation) *wire.BrowserAccountObservation {
	if v == (approval.AccountObservation{}) {
		return nil
	}
	return &wire.BrowserAccountObservation{
		State:            v.State,
		Source:           v.Source,
		PrincipalKey:     v.PrincipalKey,
		ObservedAtMillis: strconv.FormatUint(v.ObservedAtMillis, 10),
		ExpiresAtMillis:  strconv.FormatUint(v.ExpiresAtMillis, 10),
	}
}

func fromAccount(v *wire.BrowserAccountObservation) approval.AccountObservation {
	if v == nil {
		return approval.AccountObservation{}
	}
	return approval.AccountObservation{
		State:            v.State,
		Source:           v.Source,
		PrincipalKey:     v.PrincipalKey,
		ObservedAtMillis: number(v.ObservedAtMillis),
		ExpiresAtMillis:  number(v.ExpiresAtMillis),
	}
}
