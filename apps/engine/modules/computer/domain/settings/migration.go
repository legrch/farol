package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

// What a load does to settings an older build saved. Each decides from the
// document alone.

// Revised is the change that saves a document under the next revision, so that
// the invalidations a write runs are persisted.
func Revised(before *document.Object) (*document.Object, error) {
	return before.With("revision", before.Count("revision")+1), nil
}

// Withdrawable reports settings that name a verified folder without a bound
// identity, or keep a Task source that outlived its host.
func Withdrawable(d *document.Object) bool {
	return unbound(d) != d || source(d) != d
}

// Withdrawn is what such settings read as when the withdrawal cannot be saved.
func Withdrawn(d *document.Object) *document.Object {
	return source(unbound(d))
}

// Floor is the host generation below which a Task source a withdrawal dropped
// stays dropped. One already held is never lowered.
func Floor(before, withdrawn *document.Object, held uint64) uint64 {
	if before.At("nativeHosts.codex.taskSource") != nil && withdrawn.At("nativeHosts.codex.taskSource") == nil {
		return max(held, withdrawn.Count("nativeHosts.generation"))
	}
	return held
}
