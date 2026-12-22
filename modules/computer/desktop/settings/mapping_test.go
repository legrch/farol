package settings

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
)

func TestSettingsStoreExchangeReadKeepsPendingAndExactNanoseconds(t *testing.T) {
	s, _, before, pending := settingsStoreExchangeFixture(t)
	before.Pending = &pending
	type read struct {
		value delivery.Snapshot
		err   error
	}
	done := make(chan read, 1)
	go func() { value, err := s.Load(context.Background()); done <- read{value, err} }()
	call := nextSettingsStoreCall(t, s)
	snapshot := snapshotToWire(before)
	if call.Kind != "read" || wire.Validate("SettingsStoreRead", call.Body) != nil {
		t.Fatal("wrong read command")
	}
	if err := finishSettingsStoreCall(t, s, call, wire.SettingsStoreReadResult{Status: "ok", Snapshot: &snapshot}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil || !reflect.DeepEqual(got.value, before) {
			t.Fatalf("lossy read: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("read did not finish")
	}
}

func TestSettingsStoreExchangeRefusesUnboundedReadbackNumbers(t *testing.T) {
	for _, variant := range []string{"revision", "generation", "pending-generation", "pending-profile"} {
		t.Run(variant, func(t *testing.T) {
			s, _, before, pending := settingsStoreExchangeFixture(t)
			before.Pending = &pending
			done := make(chan error, 1)
			go func() { _, err := s.Load(context.Background()); done <- err }()
			call := nextSettingsStoreCall(t, s)
			snapshot := snapshotToWire(before)
			switch variant {
			case "revision":
				snapshot.Revision = "0"
			case "generation":
				snapshot.Current.Generation = "0"
			case "pending-generation":
				snapshot.Pending.ComputerGeneration = "9007199254740992"
			case "pending-profile":
				snapshot.Pending.ProfileId = "00000000-0000-4000-8000-000000000009"
			}
			if finishSettingsStoreCall(t, s, call, wire.SettingsStoreReadResult{Status: "ok", Snapshot: &snapshot}) == nil {
				t.Fatal("unbounded readback accepted")
			}
			if err := <-done; err == nil {
				t.Fatal("unbounded readback loaded")
			}
			if !s.queue.State().Fenced {
				t.Fatal("invalid reply left the exchange open")
			}
		})
	}
}

func TestSettingsDeliveryPendingFromWireKeepsEveryField(t *testing.T) {
	want := delivery.Pending{Backend: "b", OperationID: "o", ProfileID: "p", WorkspaceID: "w", RelativePath: "r", ComputerGeneration: 9, BeforeSHA256: "h", SubmittedAt: "s"}
	got, err := pendingFromWire(*PendingToWire(&want))
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	bad := *PendingToWire(&want)
	bad.ComputerGeneration = "-1"
	if _, err := pendingFromWire(bad); !errors.Is(err, delivery.ErrInvalid) {
		t.Fatal(err)
	}
}
