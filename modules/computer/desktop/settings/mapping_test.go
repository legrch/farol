package settings

import (
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/services/delivery"
)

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
