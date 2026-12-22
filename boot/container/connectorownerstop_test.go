package container

import (
	"context"
	"errors"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/transport/desktop"
)

// Real owner/boot composition with injected endpoint, clock and journals only.
// These fixtures do not prove native endpoint closure or physical UI behavior.
// The returned owner is the closed slot's, reached before the Close.
func stopOwnerFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, wire.ComputerConnectorOpen, wire.ComputerConnectorHealthRequest, *connectorsvc.Service) {
	t.Helper()
	s, j, _, _, in := connectorMutationFixture(t)
	owner := connectorSlotHandle(t, s).Attachment().Owner
	reason := "owner_stop"
	binding := connectorEndpointOf(t, s).opened(t).Endpoint.Binding
	closed, err := s.Close(context.Background(), "owner-stop", wire.ComputerConnectorClose{Binding: connectordesktop.BindingToWire(binding), Reason: &reason})
	if err != nil || closed == nil || closed.Recovery == nil || *closed.Recovery != "settled" {
		t.Fatal("fixture did not close original", closed, err)
	}
	connectorEndpointOf(t, s).live = false
	return s, j, in, wire.ComputerConnectorHealthRequest{Binding: connectordesktop.BindingToWire(binding), ExpectedInstanceId: binding.RuntimeID}, owner
}

func TestOwnerStoppedHealthUsesOriginalRetiredOwnerWithoutEffects(t *testing.T) {
	s, j, _, query, owner := stopOwnerFixture(t)
	revision, withdrawals := j.revision, j.withdrawals
	expiry := j.approval.ExpiresAt
	got := healthRead(t, s, query)
	if got.State != "stopped" || got.Reason != "owner_stopped" || got.LocalReady || got.ObservedAtMillis == nil || got.ValidUntilMillis == nil || got.LastPollSuccessMillis != nil || got.LastResponseAcceptedMillis != nil || got.NextRetryMillis != nil {
		t.Fatal("invalid stopped result", got)
	}
	j.clock.now = j.clock.now.Add(time.Second)
	next := healthRead(t, s, query)
	// The second stopped answer shows that no slot is current and the closed
	// origin is still unconsumed. The session test
	// TestHealthAnswersAnOwnerStoppedOriginBetweenTwoRecoveryChecks pins that
	// the read keeps the origin and the attempt window as they were.
	if next.State != "stopped" || *next.ObservedAtMillis == *got.ObservedAtMillis || j.revision != revision || j.withdrawals != withdrawals || !j.approval.ExpiresAt.Equal(expiry) || s.mutations().fixture().State().Reserved {
		t.Fatal("negative read altered lifecycle or authority")
	}
	if _, err := connectorsvc.Borrow(owner).Reconnect(context.Background()); err == nil {
		t.Fatal("negative read reactivated old authority")
	}
}

func TestOwnerStoppedHealthRefusesMissingCrossedOrObsoleteOrigin(t *testing.T) {
	// A consumed origin, or one whose stop presentation an Open attempt
	// retired, is reached here only through an Open ("new-open-refused"); the
	// session test TestHealthRefusesAnOriginThatCannotAnswerStopped
	// ("consumed", "not owner stopped") pins both. An origin of another owner
	// is refused by its recovery disposition, checked after the rows.
	for _, mode := range []string{"binding", "instance", "snapshot", "settings", "expired", "backend-dead", "pending-operation", "unknown-operation", "missing-ledger", "cancelled", "new-open-refused", "new-open-success"} {
		t.Run(mode, func(t *testing.T) {
			s, j, in, query, _ := stopOwnerFixture(t)
			ctx := context.Background()
			switch mode {
			case "binding":
				query.Binding.BackendGeneration = "foreign"
			case "instance":
				query.ExpectedInstanceId = "foreign"
			case "snapshot":
				query.Snapshot = healthWireQuery(uint64(s.Clock.Now().UnixMilli()), query.Binding).Snapshot
			case "settings":
				_, _ = s.root.rootState().Withdraw()
			case "expired":
				j.clock.now = j.clock.now.Add(24 * time.Hour)
			case "backend-dead":
				s.Cancel()
			case "pending-operation":
				s.mutations().fixture().Put("pending", &settingsMutationOperation{Pending: true})
			case "unknown-operation":
				s.mutations().fixture().Put("unknown", &settingsMutationOperation{})
			case "missing-ledger":
				s.root.mutations = nil
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "new-open-refused":
				in.RuntimeId = "replacement"
				in.Publication.Fence = "999"
				if _, err := s.Open(ctx, "replacement-refused", in); err == nil {
					t.Fatal("fixture open unexpectedly passed")
				}
			case "new-open-success":
				in.RuntimeId = "replacement"
				if _, err := s.Open(ctx, "replacement", in); err != nil {
					t.Fatal(err)
				}
				defer s.Shutdown()
			}
			out, err := healthCall(t, s, ctx, query, "")
			healthRefused(t, out, err)
		})
	}
	s, _, in, query, _ := stopOwnerFixture(t)
	origin := connectorRecoveryOrigin{Binding: connectordesktop.BindingFromWire(query.Binding), Publication: connectordesktop.PublicationFromWire(in.Publication),
		OwnerID: s.root.ownerID, ComputerID: s.root.computerID, Ledger: s.mutations().Records}
	foreign := origin
	foreign.OwnerID = "foreign"
	recovery := s.sessionFixture()
	if recovery.RecoveryDisposition(context.Background(), origin.Recovery()) != "settled" || recovery.RecoveryDisposition(context.Background(), foreign.Recovery()) == "settled" {
		t.Fatal("an origin of another owner was settled")
	}
}

func TestGenericOrFailedCloseCannotProduceOwnerStoppedHealth(t *testing.T) {
	for _, mode := range []string{"generic", "endpoint-failure", "startup-unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _, _, _ := connectorMutationFixture(t)
			binding := connectorEndpointOf(t, s).opened(t).Endpoint.Binding
			reason := "owner_stop"
			request := wire.ComputerConnectorClose{Binding: connectordesktop.BindingToWire(binding), Reason: &reason}
			switch mode {
			case "generic":
				request.Reason = nil
			case "endpoint-failure":
				connectorEndpointOf(t, s).fail = true
			case "startup-unknown":
				binding = connectordesktop.BindingFromWire(connectorUncertain(t, s).Endpoint.Binding)
				request.Binding = connectordesktop.BindingToWire(binding)
			}
			_, err := s.Close(context.Background(), "close", request)
			if (err != nil) != (mode != "generic") {
				t.Fatal("unexpected Close result", err)
			}
			out, readErr := healthCall(t, s, context.Background(), wire.ComputerConnectorHealthRequest{Binding: connectordesktop.BindingToWire(binding), ExpectedInstanceId: binding.RuntimeID}, "")
			healthRefused(t, out, readErr)
		})
	}
}

// Forces the actual renewal-currentness path into the close/withdraw interval.
// Deterministic injected endpoint ordering, not a native scheduling witness.
func TestOwnerStopRenewalReadAfterGuardClosureKeepsKnownAcknowledgement(t *testing.T) {
	s, j, _, _, _ := connectorMutationFixture(t)
	slot := connectorSlotHandle(t, s)
	if slot.Attachment().Renewal == nil {
		t.Fatal("fixture lacks original renewal scope")
	}
	checked := false
	connectorEndpointOf(t, s).afterClose = func() {
		called := false
		err := s.root.withRenewalCurrent(context.Background(), slot.Attachment().Renewal, func() error { called = true; return nil })
		if err == nil || called {
			t.Fatal("closed guard allowed renewal currentness")
		}
		checked = true
	}
	reason := "owner_stop"
	closed, err := s.Close(context.Background(), "owner-stop-after-renewal", wire.ComputerConnectorClose{Binding: connectorEndpointOf(t, s).current(t).Endpoint.Binding, Reason: &reason})
	if err != nil || closed == nil || !closed.Closed {
		t.Fatalf("known successful closure lost to renewal: %+v %v", closed, err)
	}
	if !checked || j.withdrawals != 1 || j.publications != 1 {
		t.Fatal("close did not retain original acknowledgement")
	}
	got := healthRead(t, s, wire.ComputerConnectorHealthRequest{Binding: closed.Binding, ExpectedInstanceId: closed.Binding.RuntimeId})
	if got.State != "stopped" || got.Reason != "owner_stopped" || got.LocalReady {
		t.Fatal("original confirmed stop was not observable", got)
	}
	if _, err := connectorsvc.Borrow(slot.Attachment().Owner).Reconnect(context.Background()); err == nil {
		t.Fatal("negative stop revived old admission")
	}
}

type ownerStopCancelWithdrawJournal struct {
	*connectorJournalFixture
	cancel context.CancelFunc
}

func (j ownerStopCancelWithdrawJournal) WithdrawConnector(ctx context.Context, id string) error {
	err := j.connectorJournalFixture.WithdrawConnector(ctx, id)
	if err == nil {
		j.cancel()
	}
	return err
}

func TestOwnerStopPresentationRefusalCannotEraseAcknowledgedClose(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	callCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Journal = ownerStopCancelWithdrawJournal{connectorJournalFixture: j, cancel: cancel}
	opened := connectorOpen(t, s, "open", in)
	reason := "owner_stop"
	closed, err := s.Close(callCtx, "close", wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding, Reason: &reason})
	if err != nil || closed == nil || !closed.Closed {
		t.Fatalf("presentation refusal erased known close: %+v %v", closed, err)
	}
	// The refused health below shows no stopped proof was invented; the
	// session test TestOwnerStopCloseRecordsTheRetiredOwnerOnlyWhenConfirmed
	// pins the kept origin without it.
	if endpoint.closes != 1 || j.withdrawals != 1 || j.publications != 1 {
		t.Fatal("presentation refusal changed closure or invented stopped proof")
	}
	out, err := healthCall(t, s, context.Background(), wire.ComputerConnectorHealthRequest{Binding: closed.Binding, ExpectedInstanceId: closed.Binding.RuntimeId}, "")
	healthRefused(t, out, err)
	if _, err := s.Close(context.Background(), "replay", wire.ComputerConnectorClose{Binding: closed.Binding, Reason: &reason}); err == nil || endpoint.closes != 1 || j.withdrawals != 1 {
		t.Fatal("known close was replayed")
	}
}

// The trusted host-pipe methods are served by the Computer desktop adapters
// (their behavior is pinned there); composition must still register all eight,
// serialized, and must pass the owners boot has not assigned yet as absent.
func TestComputerIngressRegistersTheStopAndCheckHostPipeMethods(t *testing.T) {
	methods := (&ComputerIngress{}).Methods()
	for _, name := range []string{
		"computer.stop.status", "computer.stop.admit", "computer.stop.advance", "computer.stop.refuse",
		"computer.check.claim", "computer.check.prepare", "computer.check.advance", "computer.check.observe",
		"computer.continuity.status",
	} {
		method, ok := methods[name]
		if !ok || method.Handle == nil || method.Concurrent {
			t.Fatalf("%s is not registered as a serialized method: %+v", name, method)
		}
	}
	for name, body := range map[string]string{"computer.stop.status": `{}`, "computer.continuity.status": `{}`, "computer.check.observe": `{"operationId":"check-1"}`} {
		out, err := methods[name].Handle(context.Background(), desktop.Request{Body: []byte(body)})
		var failure *workspacect.Failure
		if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatalf("%s reached an owner that boot has not assigned: %#v %v", name, out, err)
		}
	}
}
