package request

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestEveryChangeOfTheConnectorRecordNamesItsRule(t *testing.T) {
	at := time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC)
	for _, row := range []struct {
		change     Change
		kind       string
		settle     bool
		skip       bool
		holds      bool
		recordable bool
	}{
		{Stopped(connector.Stop{}, at), "publishStop", false, false, false, false},
		{Runtime(connector.RuntimeObservation{}, at), "observeRuntime", false, false, false, false},
		{Credential(connector.CredentialMissing), "recordCredential", false, false, false, false},
		{App(connector.AppSelection{}), "selectApp", false, false, false, true},
		{Client(connector.ClientSelection{}, at), "selectClient", false, false, false, true},
		{Tunnel("t"), "selectTunnel", false, false, false, false},
		{KeyBegun(nil), "beginCredential", false, false, true, false},
		{KeyCompleted("t", 1, 2), "completeCredential", true, false, false, false},
		{KeyReleased(1, 2), "releaseCredential", true, false, false, false},
		{Confirmed(connection.Call{}, at), "confirm", false, true, false, false},
	} {
		c := row.change
		if c.Kind != row.kind || !c.Formed() || c.Rule == nil || c.Settle != row.settle || c.SkipUnchanged != row.skip ||
			(c.Holds != nil) != row.holds || c.Recordable() != row.recordable || c.Revision != nil {
			t.Errorf("%s: %+v", row.kind, c)
		}
	}
}

func TestAKeyFenceRequiresTheComputerAndRevisionOfItsBinding(t *testing.T) {
	d := first(t)
	binding := &connector.KeyBinding{
		Revision:   7,
		ComputerID: d.Text("computer.computerId"),
	}
	fence := KeyBegun(binding)
	if fence.Revision == nil || *fence.Revision != 7 || !fence.Required(d) || fence.Required(nil) {
		t.Fatalf("%+v", fence)
	}
	binding.ComputerID = "another"
	if fence.Required(d) || !KeyBegun(nil).Required((*document.Object)(nil)) {
		t.Fatal("the computer is not required")
	}
}
