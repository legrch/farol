package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

// Aggregate source fixtures only: real boot mapping and owner policy with an
// injected clock, journal and endpoint. No sockets, HTTP or native-host evidence.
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

func healthString(value string) *string { return &value }

func healthCall(t *testing.T, s *computerConnector, ctx context.Context, query wire.ComputerConnectorHealthRequest, operation string) (*desktop.Outcome, error) {
	t.Helper()
	raw, err := json.Marshal(query)
	if err != nil {
		t.Fatal(err)
	}
	method, ok := s.Methods()["computer.connector.health"]
	if !ok {
		t.Fatal("inherited health method is absent")
	}
	return method.Handle(ctx, desktop.Request{Body: raw, OperationID: operation})
}

func healthRead(t *testing.T, s *computerConnector, query wire.ComputerConnectorHealthRequest) wire.ComputerConnectorHealthState {
	t.Helper()
	out, err := healthCall(t, s, context.Background(), query, "")
	if err != nil || out == nil || out.Status != "ok" {
		t.Fatalf("health read = %+v, %v", out, err)
	}
	if err := wire.Validate("ComputerConnectorHealthState", out.Data); err != nil {
		t.Fatal("invalid health response", err)
	}
	var got wire.ComputerConnectorHealthState
	if err := json.Unmarshal(out.Data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Binding != query.Binding || got.ExpectedInstanceId != query.ExpectedInstanceId {
		t.Fatal("health response crossed request correlation")
	}
	if query.Snapshot == nil {
		if got.SampleAtMillis != nil {
			t.Fatal("missing sample acquired a timestamp")
		}
	} else if got.SampleAtMillis == nil || *got.SampleAtMillis != query.Snapshot.SnapshotAtMillis {
		t.Fatal("health response lost original sample timestamp")
	}
	return got
}

func mustHealthJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func healthRefused(t *testing.T, out *desktop.Outcome, err error) {
	t.Helper()
	if err == nil && (out == nil || out.Status == "ok") {
		t.Fatalf("expected a health refusal, got %+v, %v", out, err)
	}
}

// The three layers a host-pipe observation can refuse at, each with its own
// exact shape: the wire validation answers an invalid-request outcome before
// the admission; the adapter's own refusals (admission, slot, binding, closed
// origin) are the store-unavailable failure with no outcome; the owner's
// refusals reach the wire as a refused outcome carrying the same code.
type observeShape string

const (
	observeInvalid      observeShape = "invalid request outcome"
	observeUnavailable  observeShape = "store unavailable failure"
	observeOwnerRefused observeShape = "owner refused outcome"
)

func requireObserveShape(t *testing.T, out *desktop.Outcome, err error, want observeShape) {
	t.Helper()
	var failure *workspacect.Failure
	switch want {
	case observeInvalid:
		if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatalf("got %+v, %v; want %s", out, err, want)
		}
	case observeUnavailable:
		if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || failure.Source != "authority-store" || failure.Retry != "never" {
			t.Fatalf("got %+v, %v; want %s", out, err, want)
		}
	case observeOwnerRefused:
		if err != nil || out == nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatalf("got %+v, %v; want %s", out, err, want)
		}
	default:
		t.Fatal("unknown shape", want)
	}
}

// observeClock stands for the clock the owner and the recovery check read.
// Each read reports whether the connector admission was held at that moment.
type observeClock struct {
	port.Clock
	s     *computerConnector
	armed bool
	held  []int
	hook  func(read int)
}

func (c *observeClock) Now() time.Time {
	if c.armed {
		c.held = append(c.held, connectorAdmissionHeld(c.s))
		if c.hook != nil {
			c.hook(len(c.held))
		}
	}
	return c.Clock.Now()
}

// observeState is what an observation could change that the boot side
// sees: the journal and the endpoint. The session tests pin that a health or
// polling read changes none of the session's own state (the slot and its
// flags, the check state, the closed origin, the retained participant and
// the Open attempt window):
// TestHealthReadsTheCurrentSlotThroughItsOwnerUnderTheAdmission and
// TestPollingReadsTheCurrentSlotThroughItsOwnerUnderTheAdmission.
type observeState struct {
	revision                                 uint64
	publications, withdrawals, endpointClose int
}

func observeStateOf(_ *computerConnector, j *connectorJournalFixture, endpoint *connectorEndpointFixture) observeState {
	state := observeState{revision: j.revision, publications: j.publications, withdrawals: j.withdrawals}
	if endpoint != nil {
		state.endpointClose = endpoint.closes
	}
	return state
}

func observeStateEqual(a, b observeState) bool { return a == b }

// A fixture with the shared mutation owner, as stopOwnerFixture opens it,
// whose owner and recovery check read an observeClock.
func observeMutationFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *observeClock, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, _, _, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	s.root.known().Approval = access.approval.Clone()
	deps, _, _ := chatMutationDependencies()
	var err error
	if s.root.mutations, err = settingsMutations(s.root, deps); err != nil {
		t.Fatal(err)
	}
	probe := &observeClock{Clock: s.Clock, s: s}
	s.Clock = probe
	s.sessionFixture().SetClock(probe)
	connectorOpen(t, s, "open", in)
	return s, access, probe, in
}
