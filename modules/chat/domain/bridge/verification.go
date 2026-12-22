package bridge

// AccountObservation is a consumer-owned snapshot value, not wire or authority.
// The zero value denotes an omitted/unqualified observation.
type AccountObservation struct {
	State, Source, PrincipalKey       string
	ObservedAtMillis, ExpiresAtMillis uint64
}

type Verification struct {
	Account                             AccountObservation
	Pinned                              Selection
	Required                            RequiredControls
	Binding                             Binding
	Observed                            SelectionFacts
	PreviousUserTurnID, PreviousReplyID string
	IntentDigest, EvidenceID            string
}
