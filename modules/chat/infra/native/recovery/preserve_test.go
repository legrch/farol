//go:build !darwin

package recovery

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

func TestPreserveIsRefusedOffDarwin(t *testing.T) {
	if p, err := preserve(context.Background(), port.EmptyRecoveryInput{}, port.EmptyRecoveryInspection{}, port.RecoveryRechecks{}); p != nil || err != handoff.Refused {
		t.Fatal(p, err)
	}
}
