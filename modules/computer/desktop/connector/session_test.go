package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/session"
	domain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/transport/desktop"
)

// sessionBinding is a well-formed connector binding.
var sessionBinding = wire.ComputerConnectorBinding{BuildId: "build", ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: "9007199254740993"}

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
func requireInvalid(t *testing.T, name string, out *desktop.Outcome, err error) {
	t.Helper()
	if want, _ := desktop.InvalidRequest(); err != nil || !reflect.DeepEqual(out, want) {
		t.Fatalf("%s = %+v, %v", name, out, err)
	}
}

// slotHandle is a connector socket's own slot.
type slotHandle struct{ name string }

func (slotHandle) Binding() domain.Binding     { return domain.Binding{} }
func (slotHandle) Execution() domain.Execution { return domain.Execution{} }

// registry lists each method's name and Concurrent flag.
func registry(methods map[string]desktop.Method) []string {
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

// The host-pipe and socket registries keep their exact names and flags.
func TestSessionRegistryParity(t *testing.T) {
	host := []string{
		"computer.connector.close concurrent=false",
		"computer.connector.health concurrent=false",
		"computer.connector.open concurrent=false",
		"computer.connector.polling concurrent=false",
		"computer.connector.verification concurrent=false",
	}
	if got := registry(Session{}.Methods()); !slices.Equal(got, host) {
		t.Fatalf("host registry changed:\n%s", strings.Join(got, "\n"))
	}
	socket := []string{
		"computer.connector.catalogueverify concurrent=false",
		"computer.connector.verification concurrent=false",
		"computer.connector.verify concurrent=false",
	}
	if got := registry(Session{}.SlotMethods(slotHandle{})); !slices.Equal(got, socket) {
		t.Fatalf("socket registry changed:\n%s", strings.Join(got, "\n"))
	}
}

// The host observation observes the current slot; a socket observation
// stays bound to the slot that published it.
func TestSessionVerificationObservationIsBoundToItsSlot(t *testing.T) {
	var got []session.SlotHandle
	a := Session{ObserveVerification: func(_ context.Context, q session.ObserveVerificationQuery) (*session.ObserveVerificationResult, error) {
		got = append(got, q.Slot)
		return &session.ObserveVerificationResult{Disclosure: Disclosure{state: &wire.ComputerConnectorVerificationState{}}}, nil
	}}
	slot := slotHandle{name: "published"}
	body := sessionJSON(t, "ComputerConnectorVerificationQuery", wire.ComputerConnectorVerificationQuery{Binding: sessionBinding})
	for _, method := range []desktop.Method{a.Methods()["computer.connector.verification"], a.SlotMethods(slot)["computer.connector.verification"]} {
		if out, err := method.Handle(context.Background(), desktop.Request{Body: body}); err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
	}
	if len(got) != 2 || got[0] != nil || got[1] != slot {
		t.Fatal("observation slots", got)
	}
}
