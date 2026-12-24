package descriptor

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"testing"
	"time"
)

func TestHeldIsAnotherHolderAndNothingElse(t *testing.T) {
	if !Held(fmt.Errorf("claim: %w", syscall.EWOULDBLOCK)) || Held(nil) || Held(context.DeadlineExceeded) || Held(errors.New("lock")) {
		t.Fatal("misjudged")
	}
}

func TestAWaitForAPredecessorEndsAtOneTime(t *testing.T) {
	until := time.Unix(42, 0)
	if got := AwaitPredecessor(context.Background(), until).Value(predecessorKey{}); got != until {
		t.Fatal(got)
	}
}
