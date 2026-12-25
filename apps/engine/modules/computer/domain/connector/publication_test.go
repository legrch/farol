package connector

import (
	"errors"
	"testing"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestAfterPublicationNeverLeavesARefusal(t *testing.T) {
	if AfterPublication(nil) != nil {
		t.Fatal("nil became an error")
	}
	cancelled := authority.Fail("WORKSPACE_REQUEST_CANCELLED", "connector-owner")
	err := AfterPublication(cancelled)
	var first *authority.Failure
	if kernel.Of(err) != kernel.Unknown || !errors.Is(err, cancelled) || !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || first.Source != "connector-owner" {
		t.Fatal("refusal after publication stayed a refusal", err)
	}
	own := kernel.New(kernel.Unknown, "FIXTURE_OWN_UNKNOWN")
	if AfterPublication(own) != error(own) {
		t.Fatal("an error that already says unknown was replaced")
	}
	if kernel.Of(AfterPublication(errors.New("unclassified"))) != kernel.Unknown {
		t.Fatal("unclassified error stayed classifiable")
	}
}

func TestUnconfirmedKeepsItsCauseAndIsUnknown(t *testing.T) {
	refused := authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner")
	err := Unconfirmed(refused)
	var first *authority.Failure
	if kernel.Of(err) != kernel.Unknown || !errors.Is(err, refused) || !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal("unconfirmed publication", err)
	}
	if bare := Unconfirmed(nil); kernel.Of(bare) != kernel.Unknown || !errors.As(bare, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal("unconfirmed publication without a cause", bare)
	}
}
