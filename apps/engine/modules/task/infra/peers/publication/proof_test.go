package publication

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

func TestMeasuredIsHeldOnlyWithAProvenInterrupt(t *testing.T) {
	digest, base, schema := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("9", 64)
	var last *source.Controls
	measured := Measured(func() *source.Controls { return last })
	for name, none := range map[string]*source.Controls{
		"nothing checked": nil,
		"no interrupt":    {ExecutableSHA256: digest},
	} {
		last = none
		if file, witness, held := measured(); held || file != "" || witness != (codex.InterruptSchemaWitness{}) {
			t.Fatal(name, file, witness)
		}
	}
	// What is held is read at every call.
	last = &source.Controls{ExecutableSHA256: digest,
		Interrupt: &source.Control{Kind: codex.InterruptSchemaKind, Protocol: "codex-app-server/v2", BaseSchemaSHA256: base, SchemaSHA256: schema}}
	file, witness, held := measured()
	want := codex.InterruptSchemaWitness{Kind: codex.InterruptSchemaKind, Protocol: "codex-app-server/v2", BaseSchemaSHA256: base, SchemaSHA256: schema}
	if !held || file != digest || witness != want {
		t.Fatal(file, witness, held)
	}
}
