package clock

import (
	"context"
	"testing"
	"time"
)

func TestDeadlines(t *testing.T) {
	system := System{}
	parent, cancel := system.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	end, ok := parent.Deadline()
	if !ok {
		t.Fatal("timeout gave no deadline")
	}
	child, stop := system.WithDeadline(parent, end.Add(-time.Second))
	defer stop()
	if got, ok := child.Deadline(); !ok || !got.Equal(end.Add(-time.Second)) {
		t.Fatal(got, ok)
	}
	cancel()
	if parent.Err() != context.Canceled || child.Err() != context.Canceled {
		t.Fatal(parent.Err(), child.Err())
	}
}
