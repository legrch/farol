package connector

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Health refuses a malformed body, an unknown field, an operation ID and an
// overflowing snapshot before the session; it maps the observation to
// the wire state and keeps the session's refusal.
func TestHealthValidatesTheWireAndMapsTheObservation(t *testing.T) {
	query := healthWireQuery(200_000, sessionBinding)
	body := sessionJSON(t, "ComputerConnectorHealthRequest", query)
	var got []healthQuery
	var refuse error
	observed := &sessioncap.HealthResult{
		State:                      "recent_transport",
		Reason:                     "recent_poll_success",
		LocalReady:                 true,
		ObservedAtMillis:           healthTestMillis(200_000),
		ValidUntilMillis:           healthTestMillis(245_000),
		LastPollSuccessMillis:      healthTestMillis(199_000),
		LastResponseAcceptedMillis: healthTestMillis(80_000),
		NextRetryMillis:            nil,
	}
	method := served(t, sessionDouble{health: func(_ context.Context, q healthQuery) (*sessioncap.HealthResult, error) {
		got = append(got, q)
		return observed, refuse
	}}, nil)["computer.connector.health"]
	if method.Lane != (envelope.Lane{
		Name: "health",
		Body: "ComputerConnectorHealthRequest",
	}) {
		t.Fatal("health lane", method.Lane)
	}
	overflow := query
	snapshot := *query.Snapshot
	snapshot.SnapshotAtMillis = "18446744073709551616"
	overflow.Snapshot = &snapshot
	overflowing, err := json.Marshal(overflow)
	if err != nil {
		t.Fatal(err)
	}
	for name, request := range map[string]envelope.Request{
		"malformed body":       {Body: []byte("{")},
		"unknown field":        {Body: sessionUnknown(body)},
		"operation ID":         {OperationID: "health", Body: body},
		"overflowing snapshot": {Body: overflowing},
	} {
		out, err := method.Handle(context.Background(), request)
		requireInvalid(t, name, out, err)
	}
	if len(got) != 0 {
		t.Fatal("an invalid request reached the session")
	}
	out, err := method.Handle(context.Background(), envelope.Request{Body: body})
	if err != nil || out.Status != "ok" || wire.Validate("ComputerConnectorHealthState", out.Data) != nil {
		t.Fatal("health", out, err)
	}
	var state wire.ComputerConnectorHealthState
	if err := json.Unmarshal(out.Data, &state); err != nil {
		t.Fatal(err)
	}
	want := wire.ComputerConnectorHealthState{
		Binding:                    sessionBinding,
		ExpectedInstanceId:         "instance-health",
		SampleAtMillis:             healthString("200000"),
		State:                      "recent_transport",
		Reason:                     "recent_poll_success",
		LocalReady:                 true,
		ObservedAtMillis:           healthString("200000"),
		ValidUntilMillis:           healthString("245000"),
		LastPollSuccessMillis:      healthString("199000"),
		LastResponseAcceptedMillis: healthString("80000"),
	}
	if !reflect.DeepEqual(state, want) {
		t.Fatalf("health state = %+v; want %+v", state, want)
	}
	snapshotWant, _ := healthSnapshot(query.Snapshot)
	if len(got) != 1 || got[0].Binding != heldBinding || got[0].ExpectedInstanceID != "instance-health" || !reflect.DeepEqual(got[0].Snapshot, snapshotWant) {
		t.Fatal("health query", got)
	}
	refuse = authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	if out, err := method.Handle(context.Background(), envelope.Request{Body: body}); err != nil || out.Status != "refused" || out.Code != "AUTHORITY_EXPIRED" {
		t.Fatal("refused health", out, err)
	}
	raw := errors.New("unclassified")
	refuse = raw
	if out, err := method.Handle(context.Background(), envelope.Request{Body: body}); out != nil || err != raw {
		t.Fatal("an unclassified failure was mapped", out, err)
	}
}

// An unobserved snapshot carries no sample time.
func TestHealthWithoutSnapshotHasNoSampleTime(t *testing.T) {
	query := healthWireQuery(200_000, sessionBinding)
	query.Snapshot = nil
	method := served(t, sessionDouble{health: func(_ context.Context, q healthQuery) (*sessioncap.HealthResult, error) {
		if q.Snapshot != nil {
			t.Fatal("an absent snapshot was invented")
		}
		return &sessioncap.HealthResult{
			State:  "unobserved",
			Reason: "missing_snapshot",
		}, nil
	}}, nil)["computer.connector.health"]
	out, err := method.Handle(context.Background(), envelope.Request{Body: sessionJSON(t, "ComputerConnectorHealthRequest", query)})
	var state wire.ComputerConnectorHealthState
	if err != nil || out.Status != "ok" || json.Unmarshal(out.Data, &state) != nil || state.SampleAtMillis != nil || state.ObservedAtMillis != nil {
		t.Fatal("health without snapshot", out, err)
	}
}
