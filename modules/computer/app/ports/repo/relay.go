package repo

// RelayStore is the access Store as an attachment uses it.
type RelayStore interface {
	IntentStore
	// OutcomeUnknown reports a Store error whose effect may have happened.
	OutcomeUnknown(error) bool
}
