package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// A close is digested as the reply the desktop reads: the journal of an original
// stop holds that digest across versions.
func TestACloseIsDigestedAsTheWireSpellsIt(t *testing.T) {
	settled := "settled"
	for _, build := range []string{"build", escaped} {
		binding := identity.Binding{BuildID: build, ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "9007199254740993"}
		wireBinding := wire.ComputerConnectorBinding{BuildId: build, ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: "9007199254740993"}
		for _, tc := range []struct {
			receipt connector.CloseReceipt
			reply   wire.ComputerConnectorClosed
		}{
			{connector.CloseReceipt{Binding: binding}, wire.ComputerConnectorClosed{Binding: wireBinding, Closed: true}},
			{connector.CloseReceipt{Binding: binding, Recovery: settled}, wire.ComputerConnectorClosed{Recovery: &settled, Binding: wireBinding, Closed: true}},
		} {
			want := text(t, tc.reply)
			if got := text(t, closeOf(tc.receipt)); got != want {
				t.Fatal(got, want)
			}
			if got, err := (Digest{}).CloseDigest(tc.receipt); err != nil || got != sumOf(want) {
				t.Fatal(got, err)
			}
		}
	}
	reply := `{"recovery":"settled","binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"9007199254740993"},"closed":true}`
	got, err := (Digest{}).CloseDigest(connector.CloseReceipt{Recovery: settled, Binding: identity.Binding{BuildID: "build", ProfileID: "profile",
		BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "9007199254740993"}})
	if err != nil || got != sumOf(reply) {
		t.Fatal(got, err)
	}
}
