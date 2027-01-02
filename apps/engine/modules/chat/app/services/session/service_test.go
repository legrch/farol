package session

import (
	"context"
	"errors"
	"testing"
)

// A copy taken before the attempt shares its claim.
func TestCloseIsSpentForACopyTakenBeforeIt(t *testing.T) {
	l := &lifetime{drain: errors.New("drain unconfirmed")}
	held := *l.service()
	if err := l.service().Close(context.Background(), CloseCommand{}); err != Unconfirmed {
		t.Fatal("close", err)
	}
	before := len(l.steps)
	if err := held.Close(context.Background(), CloseCommand{}); err != Refused || len(l.steps) != before {
		t.Fatal("a copy drained again", err, l.steps)
	}
}
