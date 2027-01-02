package access

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestAwaitAnswersAContextAlsoWhereNoStoreStands(t *testing.T) {
	before := context.Background()
	ctx, err := (Predecessor{Root: t.TempDir()}).AwaitStore(before, time.Second)
	if err != nil || ctx == before {
		t.Fatal(ctx, err)
	}
}

func TestOnlyAContendedLockNamesAPredecessor(t *testing.T) {
	before := Predecessor{}
	if before.IsStoreHeld(nil) || before.IsStoreHeld(errors.New("other")) || !before.IsStoreHeld(fmt.Errorf("lock: %w", unix.EWOULDBLOCK)) {
		t.Fatal("wrong predecessor")
	}
}
