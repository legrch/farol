package publication

import (
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Measured tells what the desktop proved of the interrupt of the Codex it runs
// now: the digest of that file and the witness. held is false until a check of
// the host proved it. It grants nothing: whoever takes it binds it to a file and
// a schema of its own.
func Measured(last func() *wire.TaskSourceControls) func() (executableSHA256 string, interrupt codexclient.InterruptSchemaWitness, held bool) {
	return func() (string, codexclient.InterruptSchemaWitness, bool) {
		controls := last()
		if controls == nil || controls.Interrupt == nil {
			return "", codexclient.InterruptSchemaWitness{}, false
		}
		q := controls.Interrupt
		return controls.ExecutableSha256, codexclient.InterruptSchemaWitness{Kind: q.Kind, Protocol: q.Protocol, BaseSchemaSHA256: q.BaseSchemaSha256, SchemaSHA256: q.SchemaSha256}, true
	}
}
