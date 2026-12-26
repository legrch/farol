package update

const preferencesUnreadableCode = "UPDATE_PREFERENCES_UNREADABLE"

// standing is what a discovered release is to the owner.
type standing uint8

const (
	// unjudged is a search whose choices could not be read: nothing is offered.
	unjudged standing = iota
	// absent is a search that found no newer release.
	absent
	// hidden is a release of the version the owner skipped, whatever its build.
	hidden
	// postponed is shown and only downloaded when the owner asks for it.
	postponed
	// offered may also be downloaded by an opted-in owner's timer.
	offered
)

func (f Found) standing() standing {
	switch {
	case !f.Choices.Read:
		return unjudged
	case !f.Available:
		return absent
	case f.Version == f.Choices.SkippedVersion:
		return hidden
	case f.Version == f.Choices.DeferredVersion, f.BuildID == f.DeclinedBuildID:
		return postponed
	}
	return offered
}
