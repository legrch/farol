package settings

import (
	"context"
	"encoding/json"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// Both publication methods refuse before either root effect, and a valid
// request reaches it once with the caller's operation.
func TestAuthorityRefusesBeforeAnyRootEffect(t *testing.T) {
	var reached []string
	methods := Authority{OwnerID: "owner", ComputerID: "computer",
		Deactivate: func(_ context.Context, operation string) (*wire.ComputerAuthorityDeactivateResponse, error) {
			reached = append(reached, "deactivate "+operation)
			return &wire.ComputerAuthorityDeactivateResponse{Fence: "1", StoreRevision: "1"}, nil
		},
		Publish: func(_ context.Context, operation string, _ wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
			reached = append(reached, "publish "+operation)
			return nil, context.Canceled
		}}.Methods()
	publish := func(approval string) []byte {
		raw, err := json.Marshal(wire.ComputerAuthorityPublishRequest{Fence: "1", ExpectedStoreRevision: "1", SettingsRevision: "1", Approval: json.RawMessage(approval)})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for name, method := range methods {
		for _, request := range []desktop.Request{{OperationID: "operation", Body: []byte("{")}, {Body: []byte("{}")}, {OperationID: "operation", Body: publish(`{}`)}} {
			out, err := method.Handle(context.Background(), request)
			if err != nil || method.Concurrent || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(name, out, err)
			}
		}
	}
	if len(methods) != 2 || len(reached) != 0 {
		t.Fatal("refused request reached the root", reached)
	}
	out, err := methods["computer.authority.deactivate"].Handle(context.Background(), desktop.Request{OperationID: "first", Body: []byte("{}")})
	if err != nil || out.Status != "ok" || len(reached) != 1 || reached[0] != "deactivate first" {
		t.Fatal(out, err, reached)
	}
}
