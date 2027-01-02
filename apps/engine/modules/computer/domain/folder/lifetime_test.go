package folder

import (
	"testing"
	"time"
)

func TestEitherClockEndsIt(t *testing.T) {
	for name, one := range map[string]struct {
		monotonic time.Duration
		wall      time.Duration
		want      bool
	}{
		"both left":         {time.Second, time.Second, false},
		"the machine slept": {time.Second, 0, true},
		"the wall set back": {0, time.Hour, true},
		"both gone":         {-time.Second, -time.Second, true},
	} {
		if passed(one.monotonic, one.wall) != one.want {
			t.Error(name)
		}
	}
	start := time.Now()
	until := start.Add(PickLifetime)
	if Expired(until, start) || !Expired(until, until) {
		t.Fatal("the end is not exclusive")
	}
	if !Expired(until, start.Round(0).Add(PickLifetime)) {
		t.Fatal("a wall reading past the end does not end it")
	}
}
