package authority

import (
	"context"
	"testing"
)

func TestAnOldConnectionCannotEndAReusedHoldName(t *testing.T) {
	s, _ := open(t)
	old, cancel := context.WithCancel(t.Context())
	defer cancel()
	current, leave := context.WithCancel(t.Context())
	defer leave()
	released := 0
	s.keep(current, "reused", func() { released++ })
	s.end("reused", old.Done())
	if released != 0 {
		t.Fatal("the old connection released the new hold")
	}
	s.end("reused", current.Done())
	s.end("reused", current.Done())
	if released != 1 {
		t.Fatalf("released %d times", released)
	}
}
