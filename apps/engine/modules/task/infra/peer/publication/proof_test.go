package publication

import (
	"strings"
	"testing"

	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestMeasuredIsHeldOnlyWithAProvenInterrupt(t *testing.T) {
	digest, base, schema := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("9", 64)
	var last *wire.TaskSourceControls
	measured := Measured(func() *wire.TaskSourceControls { return last })
	for name, none := range map[string]*wire.TaskSourceControls{
		"nothing checked": nil,
		"no interrupt":    {ExecutableSha256: digest},
	} {
		last = none
		if file, witness, held := measured(); held || file != "" || witness != (codexclient.InterruptSchemaWitness{}) {
			t.Fatal(name, file, witness)
		}
	}
	// What is held is read at every call.
	last = &wire.TaskSourceControls{ExecutableSha256: digest,
		Interrupt: &wire.TaskSourceControl{Kind: codexclient.InterruptSchemaKind, Protocol: "codex-app-server/v2", BaseSchemaSha256: base, SchemaSha256: schema}}
	file, witness, held := measured()
	want := codexclient.InterruptSchemaWitness{Kind: codexclient.InterruptSchemaKind, Protocol: "codex-app-server/v2", BaseSchemaSHA256: base, SchemaSHA256: schema}
	if !held || file != digest || witness != want {
		t.Fatal(file, witness, held)
	}
}
