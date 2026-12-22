package browser

import (
	wire "github.com/legrch/farol/gen/desktop/v1"
	port "github.com/legrch/farol/modules/chat/app/port/browser"
	"github.com/legrch/farol/transport/desktop"
)

func toVerification(v port.Verification) wire.BrowserVerification {
	return wire.BrowserVerification{
		Account: toAccount(v.Account),
		Pinned:  toSelection(v.Pinned), Required: toRequired(v.Required),
		Binding:            toBinding(v.Binding),
		Observed:           toFacts(v.Observed),
		PreviousUserTurnId: v.PreviousUserTurnID,
		PreviousReplyId:    v.PreviousReplyID,
		IntentDigest:       v.IntentDigest,
		EvidenceId:         v.EvidenceID,
	}
}

func fromVerification(v wire.BrowserVerification) port.Verification {
	return port.Verification{
		Account: fromAccount(v.Account),
		Pinned:  fromSelection(v.Pinned), Required: fromRequired(v.Required),
		Binding:            fromBinding(v.Binding),
		Observed:           fromFacts(v.Observed),
		PreviousUserTurnID: v.PreviousUserTurnId,
		PreviousReplyID:    v.PreviousReplyId,
		IntentDigest:       v.IntentDigest,
		EvidenceID:         v.EvidenceId,
	}
}

func toAccount(v port.AccountObservation) *wire.BrowserAccountObservation {
	if v == (port.AccountObservation{}) {
		return nil
	}
	return &wire.BrowserAccountObservation{State: v.State, Source: v.Source, PrincipalKey: v.PrincipalKey, ObservedAtMillis: desktop.Decimal(v.ObservedAtMillis), ExpiresAtMillis: desktop.Decimal(v.ExpiresAtMillis)}
}

func fromAccount(v *wire.BrowserAccountObservation) port.AccountObservation {
	if v == nil {
		return port.AccountObservation{}
	}
	return port.AccountObservation{State: v.State, Source: v.Source, PrincipalKey: v.PrincipalKey, ObservedAtMillis: desktop.Uint(v.ObservedAtMillis), ExpiresAtMillis: desktop.Uint(v.ExpiresAtMillis)}
}
