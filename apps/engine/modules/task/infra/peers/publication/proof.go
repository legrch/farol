package publication

import (
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Measured tells what the desktop proved of the interrupt of the Codex it runs
// now: the digest of that file and the witness. held is false until a check of
// the host proved it. It grants nothing: whoever takes it binds it to a file and
// a schema of its own.
func Measured(last func() *sourcepeer.Controls) func() (executableSHA256 string, interrupt selectionclient.InterruptSchemaWitness, held bool) {
	return func() (string, selectionclient.InterruptSchemaWitness, bool) {
		controls := last()
		if controls == nil || controls.Interrupt == nil {
			return "", selectionclient.InterruptSchemaWitness{}, false
		}
		return controls.ExecutableSHA256, selectionclient.InterruptSchemaWitness(*controls.Interrupt), true
	}
}
