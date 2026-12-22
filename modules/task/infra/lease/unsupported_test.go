//go:build !darwin && !linux

package lease

import (
	"context"
	"errors"
	"testing"
)

func TestOtherSystemsAreUnavailable(t *testing.T) {
	l, err := New(t.TempDir(), "build", "admission")
	if err != nil {
		t.Fatal(err)
	}
	if held, busy, err := l.Acquire(context.Background()); held != nil || busy || !errors.Is(err, ErrUnavailable) {
		t.Fatal(held, busy, err)
	}
}
