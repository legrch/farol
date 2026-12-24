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

func TestOnlyARefusalByAHolderNamesOne(t *testing.T) {
	other := errors.New("broken")
	if HeldBy(nil, "a") != nil || HeldBy(other, "a") != other {
		t.Fatal("renamed")
	}
	if got := HeldBy(syscall.EWOULDBLOCK, "a"); !Held(got) || got.Error() != "a: "+syscall.EWOULDBLOCK.Error() {
		t.Fatal(got)
	}
}
