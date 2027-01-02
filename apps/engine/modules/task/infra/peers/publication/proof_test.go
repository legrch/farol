package publication

import (
	"strings"
	"testing"

	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func TestMeasuredIsHeldOnlyWithAProvenInterrupt(t *testing.T) {
	digest, base, schema := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("9", 64)
	var last *sourcepeer.Controls
	measured := Measured(func() *sourcepeer.Controls { return last })
	for name, none := range map[string]*sourcepeer.Controls{
		"nothing checked": nil,
		"no interrupt":    {ExecutableSHA256: digest},
	} {
		last = none
		if file, witness, held := measured(); held || file != "" || witness != (selectionclient.InterruptSchemaWitness{}) {
			t.Fatal(name, file, witness)
		}
	}
	// What is held is read at every call.
	last = &sourcepeer.Controls{ExecutableSHA256: digest,
		Interrupt: &sourcepeer.Control{
			Kind:             selectionclient.InterruptSchemaKind,
			Protocol:         "codex-app-server/v2",
			BaseSchemaSHA256: base,
			SchemaSHA256:     schema,
		}}
	file, witness, held := measured()
	want := selectionclient.InterruptSchemaWitness{
		Kind:             selectionclient.InterruptSchemaKind,
		Protocol:         "codex-app-server/v2",
		BaseSchemaSHA256: base,
		SchemaSHA256:     schema,
	}
	if !held || file != digest || witness != want {
		t.Fatal(file, witness, held)
	}
}
