package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

// What a load does to settings an older build saved. Each decides from the
// document alone.

// The only text that tells an older build's pending external Send apart from a
// credential or runtime effect.
const legacyPendingApp = "Check the pending ChatGPT connection result before sending another check."

// Separable reports an older build's one outcome-unknown flag that was set for
// an external Send and nothing else.
func Separable(d *document.Object) bool {
	runtime := d.At("connectors.secureMcp.runtime")
	challenge := d.At("connectors.secureMcp.challenge")
	return d.Flag("setup.connect.outcomeUnknown") &&
		!d.Flag("connectors.secureMcp.appVerificationPending") &&
		d.Text("setup.connect.needsAction") == legacyPendingApp &&
		runtime.Text("state") == "ready" && challenge != nil &&
		runtime.Count("connectorGeneration") == d.Count("connectors.secureMcp.generation") &&
		runtime.Count("computerGeneration") == d.Count("computer.generation") &&
		challenge.Text("runtimeGeneration") == runtime.Text("runtimeGeneration") &&
		challenge.Text("buildId") == runtime.Text("buildId") &&
		challenge.Count("computerGeneration") == runtime.Count("computerGeneration")
}

// Separate records the pending Send on its own and leaves the older build's
// instruction and flag as they were.
func Separate(before *document.Object) (*document.Object, error) {
	return Revised(before.With("connectors.secureMcp.appVerificationPending", true))
}

// Revised is the change that saves a document under the next revision, so that
// the invalidations a write runs are persisted.
func Revised(before *document.Object) (*document.Object, error) {
	return before.With("revision", before.Count("revision")+1), nil
}

// Withdrawable reports settings that name a verified folder without a bound
// identity, or keep a Task source that outlived its host.
func Withdrawable(d *document.Object) bool { return unbound(d) != d || source(d) != d }

// Withdrawn is what such settings read as when the withdrawal cannot be saved.
func Withdrawn(d *document.Object) *document.Object { return source(unbound(d)) }

// Floor is the host generation below which a Task source a withdrawal dropped
// stays dropped. One already held is never lowered.
func Floor(before, withdrawn *document.Object, held uint64) uint64 {
	if before.At("nativeHosts.codex.taskSource") != nil && withdrawn.At("nativeHosts.codex.taskSource") == nil {
		return max(held, withdrawn.Count("nativeHosts.generation"))
	}
	return held
}
