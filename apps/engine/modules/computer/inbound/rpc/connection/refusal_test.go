package connection

import (
	"context"
	"errors"
	"testing"
)

func TestACallEndedBeforeItsOwnerIsCanceled(t *testing.T) {
	if err := ended(new(struct{})); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
