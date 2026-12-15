package boot

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"

	wire "github.com/legrch/farol/gen/desktop/v1"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/transport/desktop"
)

// Real owner/boot composition with injected endpoint, clock and journals only.
// These fixtures do not prove native endpoint closure or physical UI behavior.
func stopOwnerFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, wire.ComputerConnectorOpen, wire.ComputerConnectorHealthRequest) {
	t.Helper()
	s, j, _, _, in := connectorMutationFixture(t)
	reason := "owner_stop"
	binding := s.slotNow().Opened().Endpoint.Binding
	closed, err := s.Close(context.Background(), "owner-stop", wire.ComputerConnectorClose{Binding: connectordesktop.BindingToWire(binding), Reason: &reason})
	if err != nil || closed == nil || closed.Recovery == nil || *closed.Recovery != "settled" {
		t.Fatal("fixture did not close original", closed, err)
	}
	return s, j, in, wire.ComputerConnectorHealthRequest{Binding: connectordesktop.BindingToWire(binding), ExpectedInstanceId: binding.RuntimeID}
}

func TestOwnerStoppedHealthUsesOriginalRetiredOwnerWithoutEffects(t *testing.T) {
	s, j, _, query := stopOwnerFixture(t)
	origin := s.sessionFixture().Closed()
	attempts, revision, withdrawals := s.sessionFixture().RecentOpens(), j.revision, j.withdrawals
	expiry := j.approval.ExpiresAt
	got := healthRead(t, s, query)
	if got.State != "stopped" || got.Reason != "owner_stopped" || got.LocalReady || got.ObservedAtMillis == nil || got.ValidUntilMillis == nil || got.LastPollSuccessMillis != nil || got.LastResponseAcceptedMillis != nil || got.NextRetryMillis != nil {
		t.Fatal("invalid stopped result", got)
	}
	j.clock.now = j.clock.now.Add(time.Second)
	next := healthRead(t, s, query)
	if *next.ObservedAtMillis == *got.ObservedAtMillis || s.slotNow() != nil || s.sessionFixture().Closed() != origin || origin.Consumed || s.sessionFixture().RecentOpens() != attempts || j.revision != revision || j.withdrawals != withdrawals || !j.approval.ExpiresAt.Equal(expiry) || s.mutations.fixture().State().Reserved {
		t.Fatal("negative read altered lifecycle or authority")
	}
	if _, err := origin.Attachment.owner.Reconnect(context.Background()); err == nil {
		t.Fatal("negative read reactivated old authority")
	}
}

func TestOwnerStoppedHealthRefusesMissingCrossedOrObsoleteOrigin(t *testing.T) {
	for _, mode := range []string{"binding", "instance", "snapshot", "consumed", "cause", "owner", "settings", "expired", "backend-dead", "pending-operation", "unknown-operation", "missing-ledger", "cancelled", "new-open-refused", "new-open-success"} {
		t.Run(mode, func(t *testing.T) {
			s, j, in, query := stopOwnerFixture(t)
			ctx := context.Background()
			switch mode {
			case "binding":
				query.Binding.BackendGeneration = "foreign"
			case "instance":
				query.ExpectedInstanceId = "foreign"
			case "snapshot":
				query.Snapshot = healthWireQuery(uint64(s.clock.Now().UnixMilli()), query.Binding).Snapshot
			case "consumed":
				s.sessionFixture().Closed().Consumed = true
			case "cause":
				s.sessionFixture().Closed().OwnerStopped = false
			case "owner":
				s.sessionFixture().Closed().OwnerID = "foreign"
			case "settings":
				_, _ = s.root.guard.deactivate()
			case "expired":
				j.clock.now = j.clock.now.Add(24 * time.Hour)
			case "backend-dead":
				s.cancel()
			case "pending-operation":
				s.mutations.fixture().Records()["pending"] = &settingsMutationOperation{pending: true}
			case "unknown-operation":
				s.mutations.fixture().Records()["unknown"] = &settingsMutationOperation{}
			case "missing-ledger":
				s.mutations = nil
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
}

func TestGenericOrFailedCloseCannotProduceOwnerStoppedHealth(t *testing.T) {
	for _, mode := range []string{"generic", "endpoint-failure", "startup-unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _, _, _ := connectorMutationFixture(t)
			binding := s.slotNow().Opened().Endpoint.Binding
			reason := "owner_stop"
			request := wire.ComputerConnectorClose{Binding: connectordesktop.BindingToWire(binding), Reason: &reason}
			switch mode {
			case "generic":
				request.Reason = nil
			case "endpoint-failure":
				s.slotNow().Transport().(*connectorEndpointFixture).fail = true
			case "startup-unknown":
				s.sessionFixture().MarkStartupUncertain()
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
	slot := s.slotNow()
	if slot.Attachment().renewal == nil {
		t.Fatal("fixture lacks original renewal scope")
	}
	checked := false
	s.sessionFixture().WrapTransport(func(transport port.ConnectorTransport) port.ConnectorTransport {
		return recoveryClosingEndpoint{connectorEndpoint: transport, after: func() {
			called := false
			err := s.root.withRenewalCurrent(context.Background(), slot.Attachment().renewal, func() error { called = true; return nil })
			if err == nil || called {
				t.Fatal("closed guard allowed renewal currentness")
			}
			checked = true
		}}
	})
	reason := "owner_stop"
	closed, err := s.Close(context.Background(), "owner-stop-after-renewal", wire.ComputerConnectorClose{Binding: connectordesktop.BindingToWire(slot.Opened().Endpoint.Binding), Reason: &reason})
	if err != nil || closed == nil || !closed.Closed {
		t.Fatalf("known successful closure lost to renewal: %+v %v", closed, err)
	}
	if !checked || s.slotNow() != nil || j.withdrawals != 1 || j.publications != 1 {
		t.Fatal("close did not retain original acknowledgement")
	}
	got := healthRead(t, s, wire.ComputerConnectorHealthRequest{Binding: closed.Binding, ExpectedInstanceId: closed.Binding.RuntimeId})
	if got.State != "stopped" || got.Reason != "owner_stopped" || got.LocalReady {
		t.Fatal("original confirmed stop was not observable", got)
	}
	if _, err := slot.Attachment().owner.Reconnect(context.Background()); err == nil {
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
	s.journal = ownerStopCancelWithdrawJournal{connectorJournalFixture: j, cancel: cancel}
	opened, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	reason := "owner_stop"
	closed, err := s.Close(callCtx, "close", wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding, Reason: &reason})
	if err != nil || closed == nil || !closed.Closed {
		t.Fatalf("presentation refusal erased known close: %+v %v", closed, err)
	}
	if s.slotNow() != nil || endpoint.closes != 1 || j.withdrawals != 1 || j.publications != 1 || s.sessionFixture().Closed() == nil || s.sessionFixture().Closed().OwnerStopped {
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
