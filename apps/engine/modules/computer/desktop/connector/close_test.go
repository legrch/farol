package connector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The host's Close records the backend identity and ledger, derives the
// ordinary and owner stop flags from the reason, and digests exactly the
// reply it returns.
func TestHostCloseDigestsTheExactReply(t *testing.T) {
	ownerStop, parent := "owner_stop", "parent"
	ledger := &hostLedger{}
	for name, tc := range map[string]struct {
		reason, parent      *string
		ordinary, ownerStop bool
		original            string
	}{
		"ordinary":      {ordinary: true},
		"owner stop":    {reason: &ownerStop, ownerStop: true},
		"original stop": {parent: &parent, ordinary: true, original: "parent"},
	} {
		t.Run(name, func(t *testing.T) {
			var digest string
			sessions := &hostSessions{onClose: func(cmd session.CloseCommand) (err error) {
				digest, err = cmd.Acknowledge("settled")
				return err
			}}
			in := wire.ComputerConnectorClose{Binding: sessionBinding, Reason: tc.reason, OriginalStopParent: tc.parent}
			out, err := Host{Sessions: sessions, Home: hostHome{ledger: ledger}}.Close(context.Background(), "operation", in)
			if err != nil {
				t.Fatal(err)
			}
			reply := `{"recovery":"settled","binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"9007199254740993"},"closed":true}`
			sum := sha256.Sum256([]byte(reply))
			if data, _ := json.Marshal(out); string(data) != reply || digest != hex.EncodeToString(sum[:]) {
				t.Fatal(string(data), digest)
			}
			got := sessions.got[0].(session.CloseCommand)
			got.Acknowledge = nil
			want := session.CloseCommand{OperationID: "operation", Binding: BindingFromWire(sessionBinding), OriginalStopParent: tc.original,
				Ordinary: tc.ordinary, OwnerStop: tc.ownerStop, OwnerID: "owner", ComputerID: "computer", Ledger: ledger}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%+v", got)
			}
		})
	}
}

// A refused Close returns no reply, even after it was acknowledged, and a
// request outside the schema never reaches the session.
func TestHostCloseRefusals(t *testing.T) {
	sessions := &hostSessions{err: errors.New("refused"), onClose: func(cmd session.CloseCommand) error {
		_, err := cmd.Acknowledge("settled")
		return err
	}}
	h := Host{Sessions: sessions, Home: hostHome{}}
	if out, err := h.Close(context.Background(), "operation", wire.ComputerConnectorClose{Binding: sessionBinding}); out != nil || !errors.Is(err, sessions.err) {
		t.Fatal(out, err)
	}
	if out, err := h.Close(context.Background(), "operation", wire.ComputerConnectorClose{}); out != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) || len(sessions.got) != 1 {
		t.Fatal("an invalid request reached the session", out, err)
	}
}

type hostLedger struct{ repo.ConnectorLedger }
