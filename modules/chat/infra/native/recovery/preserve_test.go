//go:build !darwin

package recovery

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

func TestPreserveIsRefusedOffDarwin(t *testing.T) {
	if p, err := preserve(context.Background(), store.EmptyRecoveryInput{}, store.EmptyRecoveryInspection{}, store.RecoveryRechecks{}); p != nil || err != handoff.Refused {
		t.Fatal(p, err)
	}
}
