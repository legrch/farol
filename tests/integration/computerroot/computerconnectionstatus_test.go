package computerroot_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Uses the existing Root/endpoint fixture. Not an actual external MCP witness.
func TestConnectorSocketRegistersBoundReadOnlyVerificationObservation(t *testing.T) {
	f := newCheckNativeFixture(t, false)
	s, native, endpoint, opened := f.s, f.native, f.endpoint, f.opened
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	method, ok := endpoint.methods["computer.connector.verification"]
	if !ok {
		t.Fatal("connector socket must advertise its bound observation method")
	}
	query := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
	out, err := verificationInvoke(t, method, query)
	initial := verificationState(t, out, err)
	if initial.Receipt != nil || native.calls != 0 {
		t.Fatal("status performed List or invented proof")
	}
	out, err = verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "initial-proof"})
	proof := verificationState(t, out, err)
	if proof.Receipt == nil || native.calls != 1 {
		t.Fatal("fixture needs exactly one original verification")
	}
	for i := 0; i < 3; i++ {
		out, err = verificationInvoke(t, method, query)
		observed := verificationState(t, out, err)
		if observed.Receipt == nil || *observed.Receipt != *proof.Receipt || native.calls != 1 {
			t.Fatal("status repeated List or changed retained proof")
		}
	}
	// An old endpoint's method cannot reach another slot with the same
	// binding. No host sequence installs such a copy; the session test
	// TestObserveVerificationRefusesBeforeAnyEffectAndDisclosesNothingOnFailure
	// ("another slot") pins the slot-identity refusal, and
	// TestVerificationRefusesAnotherOrUnsettledSlotBeforeAnyEffect covers the
	// reachable Close and Open.
	if native.calls != 1 {
		t.Fatal("refused status performed native List")
	}
}

func TestConnectorSocketObservationRechecksCurrentAuthority(t *testing.T) {
	for _, mode := range []string{"revoked", "host-withdrawn", "expired", "startup-unknown", "closing", "crossed-binding", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			s, journal, native, endpoint, input := newConnectorFixture(t)
			opened := connectorOpen(t, s, "open", input)
			t.Cleanup(func() { _ = s.Shutdown() })
			query := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
			ctx := context.Background()
			switch mode {
			case "revoked":
				journal.RevokeParticipant(opened.Execution.ParticipantId)
			case "host-withdrawn":
				_, _ = s.root.rootState().Withdraw()
			case "expired":
				journal.clock.now = journal.clock.now.Add(24 * time.Hour)
			case "startup-unknown":
				if _, err := s.Close(ctx, "close", wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding}); err != nil {
					t.Fatal(err)
				}
				input.RuntimeId = "runtime-uncertain"
				query.Binding = endpoint.openUncertain(t, s, "reopen-uncertain", input).Endpoint.Binding
			case "closing":
				endpoint.closeFails(t, s)
			case "crossed-binding":
				query.Binding.RuntimeId = "foreign"
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			raw, _ := json.Marshal(query)
			out, err := endpoint.methods["computer.connector.verification"].Handle(ctx, envelope.Request{RequestID: "observe", Body: raw})
			if err == nil && out != nil && out.Status == "ok" {
				t.Fatal("invalid current authority disclosed observation")
			}
			if native.calls != 0 {
				t.Fatal("observation invoked native List")
			}
		})
	}
}

// The check operations refuse a slot whose parts carry no owner, because it
// has no verification owner. The session tests pin those refusals ("no
// owner" in TestCurrentCheckObservesTheSlotThenTheStoreThenTheProofUnderTheAdmission,
// TestArmCheckReadsTheStoreFirstAndReplacesTheSlotCheck and
// TestConfirmCheckReturnsTheCorrelationOfTheAcknowledgedCheck); this is the
// boot side of that rule.
func TestVerificationOwnerIsAbsentWithoutTheSlotOwner(t *testing.T) {
	s, _, _, _, _ := newConnectorFixture(t)
	if s.VerificationOwner(nil) != nil || s.VerificationOwner(&container.ConnectorParts{}) != nil {
		t.Fatal("a slot without an owner has a verification owner")
	}
}
