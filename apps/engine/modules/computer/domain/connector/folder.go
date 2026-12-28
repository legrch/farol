package connector

import "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"

// AuthorityVerified is what a verification found beside its answer.
type AuthorityVerified struct {
	Recorded
	WritableByOthers bool
	Drift            folder.Drift
	// Unread: the check did not read its folder in time and judged nothing.
	Unread bool
}
