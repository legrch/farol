package connector

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// healthWireQuery is a well-formed health request at now.
func healthWireQuery(now uint64, binding wire.ComputerConnectorBinding) wire.ComputerConnectorHealthRequest {
	return wire.ComputerConnectorHealthRequest{Binding: binding, ExpectedInstanceId: "instance-health", Snapshot: &wire.ComputerConnectorHealthSnapshot{
		SnapshotAtMillis: healthTestDecimal(now), RuntimeInstanceId: "instance-health", RuntimeStartedAtMillis: healthTestDecimal(now - 200_000),
		RuntimeLifecycle: "running", Live: true, Ready: true,
		ControlPlane: &wire.ComputerConnectorControlHealth{
			Status: "ok", State: "idle", ObservedAtMillis: healthString(healthTestDecimal(now - 100_000)),
			Details: &wire.ComputerConnectorControlHealthDetails{
				LastAttemptMillis: healthString(healthTestDecimal(now - 1000)), LastSuccessMillis: healthString(healthTestDecimal(now - 1000)),
				ConsecutiveFailures: "0", CurrentPollAgeSeconds: "0.125", ConfiguredWaitSeconds: "30.25", EffectiveWaitSeconds: "31.5", DeadlineSeconds: "60.75",
			},
		},
		ResponseDelivery: &wire.ComputerConnectorDeliveryHealth{
			Status: "ok", State: "accepted", ObservedAtMillis: healthString(healthTestDecimal(now - 100_000)),
			Details: &wire.ComputerConnectorDeliveryHealthDetails{
				InProgress: "0", Attempts: "1", Retries: "0", Accepted: "1", Completed: "0", TerminalFailures: "0",
				LastAcceptedMillis: healthString(healthTestDecimal(now - 120_000)), Disposition: "accepted",
			},
		},
	}}
}
func healthTestDecimal(value uint64) string { return strconv.FormatUint(value, 10) }
func healthTestMillis(value uint64) *uint64 { return &value }
func healthTestStatus(value uint32) *uint32 { return &value }

// healthSnapshot is the snapshot conversion under its original name.
var healthSnapshot = HealthSnapshotFromWire

func TestHealthMapsAllDetachedSnapshotFields(t *testing.T) {
	query := healthWireQuery(200_000, wire.ComputerConnectorBinding{})
	input := query.Snapshot
	input.RuntimeStartedAtMillis = "1000"
	input.RuntimeLimited, input.Live, input.Ready, input.Truncated = true, false, false, true
	input.ControlPlane.Status, input.ControlPlane.State, input.ControlPlane.Limited = "degraded", "backoff", true
	poll := input.ControlPlane.Details
	poll.LastErrorMillis, poll.NextRetryMillis = healthString("199500"), healthString("205000")
	poll.ConsecutiveFailures, poll.FailureCategory, poll.HttpStatus = "3", healthString("network_error"), healthTestStatus(503)
	input.ResponseDelivery.Status, input.ResponseDelivery.State, input.ResponseDelivery.Limited = "degraded", "retry", true
	delivery := input.ResponseDelivery.Details
	delivery.InProgress, delivery.Attempts, delivery.Retries, delivery.Accepted, delivery.Completed, delivery.TerminalFailures = "1", "2", "3", "4", "5", "6"
	delivery.LastCompletedMillis, delivery.LastFailureMillis = healthString("90000"), healthString("95000")
	delivery.Disposition, delivery.FailureCategory, delivery.HttpStatus = "retry", healthString("timeout"), healthTestStatus(504)
	got, err := healthSnapshot(input)
	want := &domain.ConnectionHealthSnapshot{
		SnapshotAtMillis: 200_000, RuntimeInstanceID: "instance-health", RuntimeStartedAtMillis: 1000,
		RuntimeLifecycle: "running", RuntimeLimited: true, Live: false, Ready: false, Truncated: true,
		ControlPlane: &domain.ControlPlaneHealth{Status: "degraded", State: "backoff", Limited: true, ObservedAtMillis: healthTestMillis(100_000), Details: &domain.ControlPlaneHealthDetails{
			LastAttemptMillis: healthTestMillis(199_000), LastSuccessMillis: healthTestMillis(199_000), LastErrorMillis: healthTestMillis(199_500), NextRetryMillis: healthTestMillis(205_000),
			ConsecutiveFailures: 3, CurrentPollAgeSeconds: 0.125, ConfiguredWaitSeconds: 30.25, EffectiveWaitSeconds: 31.5, DeadlineSeconds: 60.75,
			FailureCategory: healthString("network_error"), HTTPStatus: healthTestMillis(503),
		}},
		ResponseDelivery: &domain.ResponseDeliveryHealth{Status: "degraded", State: "retry", Limited: true, ObservedAtMillis: healthTestMillis(100_000), Details: &domain.ResponseDeliveryHealthDetails{
			InProgress: 1, Attempts: 2, Retries: 3, Accepted: 4, Completed: 5, TerminalFailures: 6,
			LastAcceptedMillis: healthTestMillis(80_000), LastCompletedMillis: healthTestMillis(90_000), LastFailureMillis: healthTestMillis(95_000),
			Disposition: "retry", FailureCategory: healthString("timeout"), HTTPStatus: healthTestMillis(504),
		}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot mapping = %+v, %v; want %+v", got, err, want)
	}
	*poll.FailureCategory, *poll.HttpStatus = "canceled", 401
	*delivery.FailureCategory, *delivery.HttpStatus = "http_error", 403
	*input.ControlPlane.ObservedAtMillis, *input.ResponseDelivery.ObservedAtMillis = "1", "2"
	if !reflect.DeepEqual(got, want) {
		t.Fatal("domain snapshot borrowed wire pointers")
	}
	if got, err := healthSnapshot(nil); got != nil || err != nil {
		t.Fatal("missing snapshot conversion changed absence", got, err)
	}
}

// Health refuses a malformed body, an unknown field, an operation ID and an
// overflowing snapshot before the session; it maps the observation to
// the wire state and keeps the session's refusal.
func TestHealthValidatesTheWireAndMapsTheObservation(t *testing.T) {
	query := healthWireQuery(200_000, sessionBinding)
	body := sessionJSON(t, "ComputerConnectorHealthRequest", query)
	var got []session.HealthQuery
	var refuse error
	observed := &session.HealthResult{State: "recent_transport", Reason: "recent_poll_success", LocalReady: true,
		ObservedAtMillis: healthTestMillis(200_000), ValidUntilMillis: healthTestMillis(245_000), LastPollSuccessMillis: healthTestMillis(199_000),
		LastResponseAcceptedMillis: healthTestMillis(80_000), NextRetryMillis: nil}
	method := Session{Health: func(_ context.Context, q session.HealthQuery) (*session.HealthResult, error) {
		got = append(got, q)
		return observed, refuse
	}}.Methods()["computer.connector.health"]
	if method.Lane != (envelope.Lane{Name: "health", Body: "ComputerConnectorHealthRequest"}) {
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
	want := wire.ComputerConnectorHealthState{Binding: sessionBinding, ExpectedInstanceId: "instance-health", SampleAtMillis: healthString("200000"),
		State: "recent_transport", Reason: "recent_poll_success", LocalReady: true, ObservedAtMillis: healthString("200000"), ValidUntilMillis: healthString("245000"),
		LastPollSuccessMillis: healthString("199000"), LastResponseAcceptedMillis: healthString("80000")}
	if !reflect.DeepEqual(state, want) {
		t.Fatalf("health state = %+v; want %+v", state, want)
	}
	snapshotWant, _ := HealthSnapshotFromWire(query.Snapshot)
	if len(got) != 1 || got[0].Binding != BindingFromWire(sessionBinding) || got[0].ExpectedInstanceID != "instance-health" || !reflect.DeepEqual(got[0].Snapshot, snapshotWant) {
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
	method := Session{Health: func(_ context.Context, q session.HealthQuery) (*session.HealthResult, error) {
		if q.Snapshot != nil {
			t.Fatal("an absent snapshot was invented")
		}
		return &session.HealthResult{State: "unknown", Reason: "no_snapshot"}, nil
	}}.Methods()["computer.connector.health"]
	out, err := method.Handle(context.Background(), envelope.Request{Body: sessionJSON(t, "ComputerConnectorHealthRequest", query)})
	var state wire.ComputerConnectorHealthState
	if err != nil || out.Status != "ok" || json.Unmarshal(out.Data, &state) != nil || state.SampleAtMillis != nil || state.ObservedAtMillis != nil {
		t.Fatal("health without snapshot", out, err)
	}
}

func TestHealthOfCopiesTheOwnerObservation(t *testing.T) {
	observed := &connectorsvc.ObserveHealthResult{State: "stale", Reason: "poll_stale", LocalReady: true, ObservedAtMillis: healthTestMillis(1),
		ValidUntilMillis: healthTestMillis(2), LastPollSuccessMillis: healthTestMillis(3), LastResponseAcceptedMillis: healthTestMillis(4), NextRetryMillis: healthTestMillis(5)}
	want := &client.ConnectorHealth{State: "stale", Reason: "poll_stale", LocalReady: true, ObservedAtMillis: healthTestMillis(1),
		ValidUntilMillis: healthTestMillis(2), LastPollSuccessMillis: healthTestMillis(3), LastResponseAcceptedMillis: healthTestMillis(4), NextRetryMillis: healthTestMillis(5)}
	if got := HealthOf(observed); !reflect.DeepEqual(got, want) {
		t.Fatalf("health = %+v; want %+v", got, want)
	}
}

func TestOwnerStoppedHealthNeedsAnOwner(t *testing.T) {
	c := &Connector{}
	for _, parts := range []*Parts{nil, {}} {
		if out, err := c.ObserveOwnerStoppedHealth(context.Background(), parts, "instance"); out != nil || err == nil {
			t.Fatal(out, err)
		}
	}
}
