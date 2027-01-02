package session

import (
	"context"
	"testing"
)

func TestNoConfirmationsRecordsNothing(t *testing.T) {
	if confirm := (NoConfirmations{}).Prepare(context.Background(), "7"); confirm != nil {
		t.Fatal("a confirmation to record")
	}
}
