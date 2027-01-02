package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// sessionBinding is a well-formed connector binding.
var sessionBinding = wire.ComputerConnectorBinding{
	BuildId:             "build",
	ProfileId:           "profile",
	BackendGeneration:   "backend",
	RuntimeId:           "runtime",
	ConnectorGeneration: "9007199254740993",
}

// sessionJSON marshals one well-formed request body of shape.
func sessionJSON(t *testing.T, shape string, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := wire.Validate(shape, raw); err != nil {
		t.Fatal(shape, err)
	}
	return raw
}

// sessionUnknown adds an unknown top-level field to a well-formed body.
func sessionUnknown(body []byte) []byte {
	return append([]byte(`{"pinUnknown":true,`), body[1:]...)
}

// requireInvalid requires exactly the invalid-request outcome.
func requireInvalid(t *testing.T, name string, out *envelope.Outcome, err error) {
	t.Helper()
	if want, _ := envelope.InvalidRequest(); err != nil || !reflect.DeepEqual(out, want) {
		t.Fatalf("%s = %+v, %v", name, out, err)
	}
}

// slotHandle is a connector socket's own slot.
type slotHandle struct {
	name string
}

func (slotHandle) Binding() identity.Binding     { return identity.Binding{} }
func (slotHandle) Execution() identity.Execution { return identity.Execution{} }

// registry lists each method's name and Concurrent flag.
func registry(methods map[string]envelope.Method) []string {
	var out []string
	for name, method := range methods {
		if method.Handle == nil {
			out = append(out, name+" handle=nil")
		}
		out = append(out, fmt.Sprintf("%s concurrent=%t", name, method.Concurrent))
	}
	slices.Sort(out)
	return out
}

// What the session is asked, as one value to each method.
type (
	healthQuery struct {
		Binding            identity.Binding
		ExpectedInstanceID string
		Snapshot           *connection.Sample
	}
	pollingQuery struct {
		Binding           identity.Binding
		Cycles            *uint64
		Errors            *uint64
		LastSuccessMillis *uint64
	}
	verificationQuery struct {
		Slot    sessioncap.SlotHandle
		Binding identity.Binding
	}
	verificationResult struct {
		State identity.VerificationState
	}
)

// sessionDouble answers what a test gives it; a call it was given no answer for
// panics.
type sessionDouble struct {
	health  func(context.Context, healthQuery) (*sessioncap.HealthResult, error)
	polling func(context.Context, pollingQuery) (*clientport.ConnectorPolling, error)
	observe func(context.Context, verificationQuery) (*verificationResult, error)
}

func (s sessionDouble) Health(ctx context.Context, binding identity.Binding, instance string, snapshot *connection.Sample) (*sessioncap.HealthResult, error) {
	return s.health(ctx, healthQuery{
		Binding:            binding,
		ExpectedInstanceID: instance,
		Snapshot:           snapshot,
	})
}
func (s sessionDouble) Polling(ctx context.Context, params capabilityport.ConnectionPollingParams) (*clientport.ConnectorPolling, error) {
	return s.polling(ctx, pollingQuery{
		Binding:           params.Binding,
		Cycles:            params.Cycles,
		Errors:            params.Failures,
		LastSuccessMillis: params.LastSuccessMillis,
	})
}
func (s sessionDouble) ObserveVerification(ctx context.Context, slot sessioncap.SlotHandle, binding identity.Binding) (identity.VerificationState, error) {
	out, err := s.observe(ctx, verificationQuery{
		Slot:    slot,
		Binding: binding,
	})
	if out == nil {
		return identity.VerificationState{}, err
	}
	return out.State, err
}

// served are all the methods of the server of slot.
func served(t *testing.T, owner Session, slot sessioncap.SlotHandle) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(owner, slot).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.ConnectorServiceHealthProcedure, computerv1connect.ConnectorServicePollingProcedure,
		computerv1connect.ConnectorServiceObserveVerificationProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

// The methods keep their exact names, and none runs beside the other calls.
func TestSessionRegistryParity(t *testing.T) {
	want := []string{
		"computer.connector.health concurrent=false",
		"computer.connector.polling concurrent=false",
		"computer.connector.verification concurrent=false",
	}
	methods := served(t, sessionDouble{}, nil)
	if got := registry(methods); !slices.Equal(got, want) {
		t.Fatalf("registry changed:\n%s", strings.Join(got, "\n"))
	}
	for name, method := range methods {
		if name != "computer.connector.health" && method.Lane != (envelope.Lane{}) || method.Shared || wire.RequiresOperationID(name) {
			t.Error(name, method.Lane)
		}
	}
}

// A call whose caller left before the session was asked is answered as the
// session answers one that has not had its turn, and does not reach it.
func TestACallThatEndedDoesNotReachTheSession(t *testing.T) {
	ctx, leave := context.WithCancel(t.Context())
	leave()
	methods := served(t, sessionDouble{}, slotHandle{})
	for name, body := range map[string][]byte{
		"computer.connector.health":       sessionJSON(t, "ComputerConnectorHealthRequest", healthWireQuery(200_000, sessionBinding)),
		"computer.connector.polling":      sessionJSON(t, "ComputerConnectorPollingRequest", wire.ComputerConnectorPollingRequest{Binding: sessionBinding}),
		"computer.connector.verification": sessionJSON(t, "ComputerConnectorVerificationQuery", wire.ComputerConnectorVerificationQuery{Binding: sessionBinding}),
	} {
		out, err := methods[name].Handle(ctx, envelope.Request{Body: body})
		if name == "computer.connector.health" || name == "computer.connector.polling" {
			var failure *domain.WorkspaceFailure
			if out != nil || !errors.As(err, &failure) {
				t.Error(name, out, err)
			}
			continue
		}
		if err != nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Error(name, out, err)
		}
	}
}
