package clock

import (
	"testing"
	"time"
)

func TestNowFallsBetweenSystemReadings(t *testing.T) {
	before := time.Now()
	now := Client{}.Now()
	if now.Before(before) || now.After(time.Now()) {
		t.Fatal(now)
	}
}
