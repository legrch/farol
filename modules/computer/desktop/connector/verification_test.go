package connector

import (
	"bytes"
	"encoding/json"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// A disclosure encodes as exactly its wire state, before and after an
// observation sets the echoed check ID on that same state.
func TestDisclosureEncodesAsItsWireState(t *testing.T) {
	digest := "<&> "
	binding := wire.ComputerConnectorBinding{BuildId: "build", ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: "1"}
	state := &wire.ComputerConnectorVerificationState{Binding: binding, ReceiptSha256: &digest}
	encode := func(value any) []byte {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	disclosed := Disclose(state)
	if got, want := encode(disclosed), encode(state); !bytes.Equal(got, want) {
		t.Fatalf("disclosure = %s; want %s", got, want)
	}
	check := "check"
	observed := disclosed.Observed(&check)
	if state.CheckId != &check {
		t.Fatal("the observation did not report its check ID on the state")
	}
	if got, want := encode(observed), encode(state); !bytes.Equal(got, want) {
		t.Fatalf("observed = %s; want %s", got, want)
	}
}
