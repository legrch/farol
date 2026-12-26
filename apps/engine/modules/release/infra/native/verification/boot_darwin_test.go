package verification

import (
	"testing"
	"time"
)

func TestBootedIsInThePast(t *testing.T) {
	at, known := booted()
	if now := time.Now().UnixMilli(); !known || at <= 0 || at > now {
		t.Errorf("booted at %d, known %v, now %d", at, known, now)
	}
}
