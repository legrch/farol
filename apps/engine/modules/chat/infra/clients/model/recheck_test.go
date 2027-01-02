package model_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
)

func TestOriginalObservationCannotRefreshCapturedModelLifetime(t *testing.T) {
	f := existingOwners(t)
	captured := prepare(t, f)
	for _, now := range []uint64{0, 89, 5091, 9000, 1 << 53} {
		if err := modelclient.RecheckBrowser(captured, f.capture, f.source, now); err != domain.ErrApprovalStale {
			t.Fatalf("invalid/stale time %d accepted: %v", now, err)
		}
	}
	if err := modelclient.RecheckBrowser(captured, f.capture, f.source, 5090); err != nil {
		t.Fatal("inclusive maximum observation age incorrectly rejected")
	}
}

func TestRecheckRefusesAnEmptyCapture(t *testing.T) {
	if err := (modelclient.BrowserCapture{}).Recheck(1); err != modelclient.Invalid {
		t.Fatal(err)
	}
}
