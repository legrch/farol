package connector

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func pollingNumber(value uint64) *uint64 { return &value }

// Polling refuses a malformed body, an unknown field and an operation ID
// before the session; it passes the samples through, maps the observation to
// the wire state and keeps the session's refusal.
func TestPollingValidatesTheWireAndMapsTheObservation(t *testing.T) {
	cycles, errs, last := "7", "0", "199000"
	request := wire.ComputerConnectorPollingRequest{
		Binding: sessionBinding,
		Samples: wire.ComputerConnectorPollingSamples{
			Cycles:            &cycles,
			Errors:            &errs,
			LastSuccessMillis: &last,
		},
	}
	body := sessionJSON(t, "ComputerConnectorPollingRequest", request)
	var got []pollingQuery
	var refuse error
	method := served(t, sessionDouble{polling: func(_ context.Context, q pollingQuery) (*clientport.ConnectorPolling, error) {
		got = append(got, q)
		return &clientport.ConnectorPolling{
			State:            "recent",
			ObservedAtMillis: 200_000,
			Cycles:           pollingNumber(7),
			Errors:           pollingNumber(0),
			AgeSeconds:       pollingNumber(1),
		}, refuse
	}}, nil)["computer.connector.polling"]
	for name, request := range map[string]envelope.Request{
		"malformed body": {Body: []byte("{")},
		"unknown field":  {Body: sessionUnknown(body)},
		"operation ID":   {OperationID: "polling", Body: body},
	} {
		out, err := method.Handle(context.Background(), request)
		requireInvalid(t, name, out, err)
	}
	if len(got) != 0 {
		t.Fatal("an invalid request reached the session")
	}
	out, err := method.Handle(context.Background(), envelope.Request{Body: body})
	if err != nil || out.Status != "ok" || wire.Validate("ComputerConnectorPollingState", out.Data) != nil {
		t.Fatal("polling", out, err)
	}
	var state wire.ComputerConnectorPollingState
	if err := json.Unmarshal(out.Data, &state); err != nil {
		t.Fatal(err)
	}
	age := "1"
	want := wire.ComputerConnectorPollingState{
		Binding:          sessionBinding,
		State:            "recent",
		ObservedAtMillis: "200000",
		Cycles:           &cycles,
		Errors:           &errs,
		AgeSeconds:       &age,
	}
	if !reflect.DeepEqual(state, want) {
		t.Fatalf("polling state = %+v; want %+v", state, want)
	}
	query := pollingQuery{
		Binding:           heldBinding,
		Cycles:            pollingNumber(7),
		Errors:            pollingNumber(0),
		LastSuccessMillis: pollingNumber(199_000),
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], query) {
		t.Fatal("polling query", got)
	}
	refuse = authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	if out, err := method.Handle(context.Background(), envelope.Request{Body: body}); err != nil || out.Status != "refused" || out.Code != "AUTHORITY_EXPIRED" {
		t.Fatal("refused polling", out, err)
	}
	raw := errors.New("unclassified")
	refuse = raw
	if out, err := method.Handle(context.Background(), envelope.Request{Body: body}); out != nil || err != raw {
		t.Fatal("an unclassified failure was mapped", out, err)
	}
}

// Absent samples stay absent; a decimal past uint64 is refused.
func TestAnAbsentSampleStaysAbsent(t *testing.T) {
	asked := 0
	method := served(t, sessionDouble{polling: func(_ context.Context, q pollingQuery) (*clientport.ConnectorPolling, error) {
		asked++
		if q.Cycles != nil || q.Errors == nil || *q.Errors != 18446744073709551615 || q.LastSuccessMillis != nil {
			t.Fatal("absent sample", q)
		}
		return &clientport.ConnectorPolling{
			State:            "unknown",
			ObservedAtMillis: 1,
			Errors:           q.Errors,
		}, nil
	}}, nil)["computer.connector.polling"]
	call := func(errs string) (*envelope.Outcome, error) {
		raw, err := json.Marshal(wire.ComputerConnectorPollingRequest{
			Binding: sessionBinding,
			Samples: wire.ComputerConnectorPollingSamples{Errors: &errs},
		})
		if err != nil {
			t.Fatal(err)
		}
		return method.Handle(context.Background(), envelope.Request{Body: raw})
	}
	out, err := call("18446744073709551615")
	var state wire.ComputerConnectorPollingState
	if err != nil || json.Unmarshal(out.Data, &state) != nil || state.Cycles != nil || state.AgeSeconds != nil || state.Errors == nil || *state.Errors != "18446744073709551615" {
		t.Fatal(out, err)
	}
	out, err = call("18446744073709551616")
	requireInvalid(t, "overflow", out, err)
	if asked != 1 {
		t.Fatal("an overflowing sample reached the session")
	}
}
