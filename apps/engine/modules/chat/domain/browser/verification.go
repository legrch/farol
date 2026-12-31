package browser

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Verification is a fresh one-Send witness for the exact lease/document and
// immutable intent. Desktop rechecks controls and available account snapshots
// before insertion/Send; a detected mismatch produces NotSent, never a fallback.
// An account snapshot cannot prove which provider account accepts the effect.
// Pinned is configured scope correlation. Observed contains only independent
// public controls, revalidated each turn; neither grants account/connector authority.
type VerifySendRequest struct {
	Required                            selection.RequiredControls
	Binding                             turn.Binding
	Requested                           selection.Selection
	PreviousUserTurnID, PreviousReplyID string
	IntentDigest                        string
	DeadlineMillis                      uint64
}

// Account is an independently observed snapshot tied to this exact witness.
// Zero means unqualified. It is never derived from Pinned.AccountID and grants
// no authority; account-approved composition must check a current private grant.
type SendVerification struct {
	Account                             approval.AccountObservation
	Pinned                              selection.Selection
	Required                            selection.RequiredControls
	Binding                             turn.Binding
	Observed                            selection.Facts
	PreviousUserTurnID, PreviousReplyID string
	IntentDigest, EvidenceID            string
}

func ValidVerification(request VerifySendRequest, proof *SendVerification) bool {
	return proof != nil && request.Requested.Valid() && proof.Binding == request.Binding && proof.Pinned == request.Requested && proof.Required == request.Required && proof.Observed.Matches(request.Requested, request.Required) && proof.PreviousUserTurnID == request.PreviousUserTurnID && proof.PreviousReplyID == request.PreviousReplyID && proof.IntentDigest == request.IntentDigest && opaque.Valid(proof.EvidenceID)
}

// Evidence is what is known of a turn's selection. A zero EvidenceID is a turn
// without a verification.
func (v SendVerification) Evidence(requested selection.Selection, resolution selection.ModelResolution) selection.Evidence {
	e := selection.Evidence{Requested: requested, Resolution: resolution, ResolutionSource: "unknown", AdmissionSource: "unknown", ObservationSource: "unknown", PinnedSource: "configured-pinned-scope", Observed: (selection.Facts{}).Projection()}
	if resolution != (selection.ModelResolution{}) {
		e.ResolutionSource = "configured"
	}
	if v.EvidenceID != "" {
		e.Admitted = requested
		e.AdmissionSource = "chat-policy"
		e.Observed = v.Observed.Projection()
		e.ObservationSource = "field-facts"
		e.EvidenceID = v.EvidenceID
	}
	return e
}
