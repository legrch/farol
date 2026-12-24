package computerroot_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	"github.com/legrch/farol/transport/desktop"
)

func verificationInvoke(t *testing.T, method desktop.Method, body any) (*desktop.Outcome, error) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return method.Handle(context.Background(), desktop.Request{RequestID: "probe", Body: raw})
}

func verificationOpen(t *testing.T) (*computerConnector, *connectorJournalFixture, *settingsNativeFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	return verificationOpenThrough(t, nil)
}

// verificationOpenThrough opens with the root's native replaced by
// wrap(native) first, so the slot's route uses the wrapper. A nil wrap keeps
// the native.
func verificationOpenThrough(t *testing.T, wrap func(*settingsNativeFixture) computerstore.Workspace) (*computerConnector, *connectorJournalFixture, *settingsNativeFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	s, journal, native, _, input := newConnectorFixture(t)
	if wrap != nil {
		s.root.native = wrap(native)
	}
	hash := sha256.Sum256([]byte("visible-challenge"))
	value := hex.EncodeToString(hash[:])
	input.ChallengeSha256 = &value
	out := connectorOpen(t, s, "open", input)
	return s, journal, native, out
}

func verificationState(t *testing.T, out *desktop.Outcome, err error) wire.ComputerConnectorVerificationState {
	t.Helper()
	if err != nil || out == nil || out.Status != "ok" {
		t.Fatalf("verification failed: %+v %v", out, err)
	}
	if err := wire.Validate("ComputerConnectorVerificationState", out.Data); err != nil {
		t.Fatal(err)
	}
	var state wire.ComputerConnectorVerificationState
	if err := json.Unmarshal(out.Data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}
