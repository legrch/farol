package updater

// Classified is a failure type that answers the updater's certainty
// rule itself. UpdaterUnknown is true for a nil receiver.
type Classified interface {
	error
	UpdaterUnknown() bool
}

// ClassifiedRefusal is a failure type that can be a clean pre-acknowledgement
// refusal. UpdaterRefusal reads the direct failure only and never unwraps; ok
// is false for a nil receiver and for every internal or uncertain failure.
type ClassifiedRefusal interface {
	error
	UpdaterRefusal() (phase, code string, ok bool)
}

// ClassifiedOutcome is an application failure that the updater reports as the
// execution's own refusal: the execution and the recovery owners only.
type ClassifiedOutcome interface {
	error
	UpdaterOutcome() (phase, code string, ok bool)
}
