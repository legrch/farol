package resume

import (
	"testing"

	"github.com/legrch/farol/modules/computer/infra/admission"
)

func TestTheSlotHoldClaimsTheConnectorsOperation(t *testing.T) {
	owner := &admission.Slot{}
	hold := Slot{Owner: owner}
	if hold.Held() {
		t.Fatal("held")
	}
	release, ok := hold.Hold()
	if !ok || !hold.Held() || !owner.Busy() {
		t.Fatal("not claimed")
	}
	if _, again := hold.Hold(); again {
		t.Fatal("it was given twice")
	}
	release()
	if hold.Held() {
		t.Fatal("it stayed held")
	}
}
