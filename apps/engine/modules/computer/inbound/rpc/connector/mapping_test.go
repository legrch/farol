package connector

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

type wireVerificationState = wire.ComputerConnectorVerificationState

// heldBinding is sessionBinding as the session holds it.
var heldBinding = identity.Binding{
	BuildID:             "build",
	ProfileID:           "profile",
	BackendGeneration:   "backend",
	RuntimeID:           "runtime",
	ConnectorGeneration: "9007199254740993",
}

func healthString(value string) *string { return &value }

// healthWireQuery is a well-formed health request at now.
func healthWireQuery(now uint64, binding wire.ComputerConnectorBinding) wire.ComputerConnectorHealthRequest {
	return wire.ComputerConnectorHealthRequest{
		Binding:            binding,
		ExpectedInstanceId: "instance-health",
		Snapshot: &wire.ComputerConnectorHealthSnapshot{
			SnapshotAtMillis:       healthTestDecimal(now),
			RuntimeInstanceId:      "instance-health",
			RuntimeStartedAtMillis: healthTestDecimal(now - 200_000),
			RuntimeLifecycle:       "running",
			Live:                   true,
			Ready:                  true,
			ControlPlane: &wire.ComputerConnectorControlHealth{
				Status:           "ok",
				State:            "idle",
				ObservedAtMillis: healthString(healthTestDecimal(now - 100_000)),
				Details: &wire.ComputerConnectorControlHealthDetails{
					LastAttemptMillis:     healthString(healthTestDecimal(now - 1000)),
					LastSuccessMillis:     healthString(healthTestDecimal(now - 1000)),
					ConsecutiveFailures:   "0",
					CurrentPollAgeSeconds: "0.125",
					ConfiguredWaitSeconds: "30.25",
					EffectiveWaitSeconds:  "31.5",
					DeadlineSeconds:       "60.75",
				},
			},
			ResponseDelivery: &wire.ComputerConnectorDeliveryHealth{
				Status:           "ok",
				State:            "accepted",
				ObservedAtMillis: healthString(healthTestDecimal(now - 100_000)),
				Details: &wire.ComputerConnectorDeliveryHealthDetails{
					InProgress:         "0",
					Attempts:           "1",
					Retries:            "0",
					Accepted:           "1",
					Completed:          "0",
					TerminalFailures:   "0",
					LastAcceptedMillis: healthString(healthTestDecimal(now - 120_000)),
					Disposition:        "accepted",
				},
			},
		},
	}
}
func healthTestDecimal(value uint64) string { return strconv.FormatUint(value, 10) }
func healthTestMillis(value uint64) *uint64 { return &value }
func healthTestStatus(value uint32) *uint32 { return &value }

// snapshotMessage is the wire's snapshot as the contract carries it.
func snapshotMessage(t *testing.T, input *wire.ComputerConnectorHealthSnapshot) *computerv1.ConnectorHealthSnapshot {
	t.Helper()
	message, err := decodedSnapshot(input)
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func decodedSnapshot(input *wire.ComputerConnectorHealthSnapshot) (*computerv1.ConnectorHealthSnapshot, error) {
	if input == nil {
		return nil, nil
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	message := new(computerv1.ConnectorHealthSnapshot)
	return message, protojson.Unmarshal(raw, message)
}

// healthSnapshot is the snapshot conversion from the wire's spelling.
func healthSnapshot(input *wire.ComputerConnectorHealthSnapshot) (*connection.Sample, error) {
	message, err := decodedSnapshot(input)
	if err != nil {
		return nil, err
	}
	return snapshot(message)
}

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
	want := &connection.Sample{
		SnapshotAtMillis:       200_000,
		RuntimeInstanceID:      "instance-health",
		RuntimeStartedAtMillis: 1000,
		RuntimeLifecycle:       "running",
		RuntimeLimited:         true,
		Live:                   false,
		Ready:                  false,
		Truncated:              true,
		ControlPlane: &connection.ControlPlane{
			Status:           "degraded",
			State:            "backoff",
			Limited:          true,
			ObservedAtMillis: healthTestMillis(100_000),
			Details: &connection.ControlPlaneDetails{
				LastAttemptMillis:     healthTestMillis(199_000),
				LastSuccessMillis:     healthTestMillis(199_000),
				LastErrorMillis:       healthTestMillis(199_500),
				NextRetryMillis:       healthTestMillis(205_000),
				ConsecutiveFailures:   3,
				CurrentPollAgeSeconds: 0.125,
				ConfiguredWaitSeconds: 30.25,
				EffectiveWaitSeconds:  31.5,
				DeadlineSeconds:       60.75,
				FailureCategory:       healthString("network_error"),
				HTTPStatus:            healthTestMillis(503),
			},
		},
		ResponseDelivery: &connection.Delivery{
			Status:           "degraded",
			State:            "retry",
			Limited:          true,
			ObservedAtMillis: healthTestMillis(100_000),
			Details: &connection.DeliveryDetails{
				InProgress:          1,
				Attempts:            2,
				Retries:             3,
				Accepted:            4,
				Completed:           5,
				TerminalFailures:    6,
				LastAcceptedMillis:  healthTestMillis(80_000),
				LastCompletedMillis: healthTestMillis(90_000),
				LastFailureMillis:   healthTestMillis(95_000),
				Disposition:         "retry",
				FailureCategory:     healthString("timeout"),
				HTTPStatus:          healthTestMillis(504),
			},
		},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot mapping = %+v, %v; want %+v", got, err, want)
	}
	message := snapshotMessage(t, input)
	if got, err = snapshot(message); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	poll2, delivery2 := message.ControlPlane, message.ResponseDelivery
	*poll2.Details.FailureCategory, *poll2.Details.HttpStatus = "canceled", 401
	*delivery2.Details.FailureCategory, *delivery2.Details.HttpStatus = "http_error", 403
	*poll2.ObservedAtMillis, *delivery2.ObservedAtMillis = 1, 2
	if !reflect.DeepEqual(got, want) {
		t.Fatal("domain snapshot borrowed the message's pointers")
	}
	if got, err := healthSnapshot(nil); got != nil || err != nil {
		t.Fatal("missing snapshot conversion changed absence", got, err)
	}
}

// A part that is no finite number drops the whole read, also one that the wire
// would not admit.
func TestASecondThatIsNoNumberDropsTheRead(t *testing.T) {
	for _, value := range []string{"NaN", "+Inf", "-Inf", "1e9999", "", "x"} {
		for i := range 4 {
			details := healthWireQuery(200_000, sessionBinding).Snapshot
			d := details.ControlPlane.Details
			*[]*string{&d.CurrentPollAgeSeconds, &d.ConfiguredWaitSeconds, &d.EffectiveWaitSeconds, &d.DeadlineSeconds}[i] = value
			if got, err := healthSnapshot(details); got != nil || err != errRequest {
				t.Error(value, i, got, err)
			}
		}
	}
}

// The disclosed binding reaches the wire as the desktop spells it.
func TestADisclosedStateIsTheWiresOwn(t *testing.T) {
	answer, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(state(identity.VerificationState{Binding: heldBinding}))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(json.RawMessage(answer))
	if want, err := json.Marshal(wireVerificationState{Binding: sessionBinding}); err != nil || string(got) != string(want) ||
		wire.Validate("ComputerConnectorVerificationState", got) != nil {
		t.Fatalf("%s\n%s %v", got, want, err)
	}
}
