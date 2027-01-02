package connection

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestSavedConnectionFollowsOnlyItsOwnPublication(t *testing.T) {
	d, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	d = d.With("connectors.secureMcp.tunnelId", "one")
	binding := connector.KeyBinding{
		Revision:   d.Count("revision"),
		ComputerID: d.Text("computer.computerId"),
	}
	if _, refusal := Admit(d, binding, "one", nil, nil); refusal != domain.ErrConnectorCredential {
		t.Fatal(refusal)
	}
	d = d.With("connectors.secureMcp.credential", "stored")
	held, refusal := Admit(d, binding, "one", nil, nil)
	if refusal != "" || !KeySaved(held, "one") || KeySaved(held, "two") {
		t.Fatal("wrong tunnel or key", refusal)
	}
	generation := held.Computer.Generation
	if _, ok := Follow(d, binding, generation); !ok {
		t.Fatal("lost the original settings")
	}
	for _, changed := range []*document.Object{nil, d.With("revision", binding.Revision+1),
		d.With("computer.computerId", "other"), d.With("computer.generation", generation+1)} {
		if _, ok := Follow(changed, binding, generation); ok {
			t.Fatal("followed another revision or computer")
		}
	}
	fenced := d.With("setup.connect.outcomeUnknown", true)
	if _, refusal := Admit(fenced, binding, "two", nil, nil); refusal != BindingChanged {
		t.Fatal("binding must be checked before uncertainty", refusal)
	}
	if _, refusal := Admit(fenced, binding, "one", nil, nil); refusal != domain.ErrConnectorUnknown {
		t.Fatal("replayed a key change", refusal)
	}
	key := connector.NewSecret("fixture-key-00000000000000000000")
	recovery := &connector.KeyRecovery{
		Revision:   binding.Revision,
		Generation: held.Connector.Generation,
	}
	if _, refusal := Admit(fenced, binding, "one", &key, recovery); refusal != "" {
		t.Fatal(refusal)
	}
	recovery.Generation++
	if _, refusal := Admit(fenced, binding, "one", &key, recovery); refusal != "CONNECTOR_RECOVERY_STALE" {
		t.Fatal(refusal)
	}
}
