package connector

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/session"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

func openBody(t *testing.T) (wire.ComputerConnectorOpen, []byte) {
	t.Helper()
	in := wire.ComputerConnectorOpen{Publication: wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3",
		ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}, RuntimeId: "runtime", ConnectorGeneration: "9007199254740993", LaunchDigest: strings.Repeat("b", 64)}
	return in, sessionJSON(t, "ComputerConnectorOpen", in)
}

// Open refuses a malformed body, an unknown field and a missing operation ID
// before the session; it passes the decoded request and operation through.
func TestOpenValidatesTheWireBeforeTheSession(t *testing.T) {
	in, body := openBody(t)
	var calls []string
	opened := &wire.ComputerConnectorOpened{Endpoint: wire.ComputerConnectorEndpoint{Binding: sessionBinding}}
	method := Session{Open: func(_ context.Context, operation string, got wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
		if !reflect.DeepEqual(got, in) {
			t.Fatal("decoded request changed", got)
		}
		calls = append(calls, operation)
		return opened, nil
	}}.Methods()["computer.connector.open"]
	for name, request := range map[string]desktop.Request{
		"malformed body":       {OperationID: "open", Body: []byte("{")},
		"unknown field":        {OperationID: "open", Body: sessionUnknown(body)},
		"missing operation ID": {Body: body},
	} {
		out, err := method.Handle(context.Background(), request)
		requireInvalid(t, name, out, err)
	}
	out, err := method.Handle(context.Background(), desktop.Request{OperationID: "open", Body: body})
	want, _ := json.Marshal(opened)
	if err != nil || out.Status != "ok" || out.Code != "" || string(out.Data) != string(want) || len(calls) != 1 || calls[0] != "open" {
		t.Fatal("open", out, err, calls)
	}
}

// Only the participant owner's refusal before any publication is the exact
// before-publication refusal; every other failure keeps its own outcome.
func TestOpenMapsTheRefusalBeforePublication(t *testing.T) {
	_, body := openBody(t)
	for _, test := range []struct {
		name         string
		err          error
		status, code string
	}{
		{"before publication", &session.BeforePublication{}, "refused", "connector_open_refused_before_publication"},
		{"policy refusal", authority.Fail("AUTHORITY_EXPIRED", "task-grant"), "refused", "AUTHORITY_EXPIRED"},
	} {
		method := Session{Open: func(context.Context, string, wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
			return nil, test.err
		}}.Methods()["computer.connector.open"]
		out, err := method.Handle(context.Background(), desktop.Request{OperationID: "open", Body: body})
		if err != nil || out == nil || out.Status != test.status || out.Code != test.code || len(out.Data) != 0 {
			t.Fatal(test.name, out, err)
		}
	}
	raw := errors.New("unclassified")
	method := Session{Open: func(context.Context, string, wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
		return nil, raw
	}}.Methods()["computer.connector.open"]
	if out, err := method.Handle(context.Background(), desktop.Request{OperationID: "open", Body: body}); out != nil || err != raw {
		t.Fatal("an unclassified failure was mapped", out, err)
	}
}
