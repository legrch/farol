package recovery

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

func TestPendingPathIsTheRootSibling(t *testing.T) {
	for root, want := range map[string]string{
		"/private/tmp/Farol Dev/farol-state/go-core":    "/private/tmp/Farol Dev/farol-state/go-core.empty-recovery.pending",
		"/a/io.github.legrch.farol/farol-state/go-core": "/a/io.github.legrch.farol/farol-state/go-core.empty-recovery.pending",
		"/go-core": "/go-core.empty-recovery.pending",
	} {
		if got := PendingPath(root); got != want {
			t.Errorf("PendingPath(%q) = %q, want %q", root, got, want)
		}
	}
}

func TestArchiveVerifyRefusesMissingEvidence(t *testing.T) {
	if err := (Archive{}).Verify(context.Background(), port.RecoveryProfile{}, port.RecoveryRoot{}, port.RecoveryRoot{}, nil); err != handoff.Refused {
		t.Fatal(err)
	}
}
