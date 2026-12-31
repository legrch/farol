//go:build !darwin && !linux

package scratch

import (
	"context"
	"errors"
	"testing"
)

func TestTaskReadScratchUnsupportedPlatformRefuses(t *testing.T) {
	q := New("/app/tmp")
	if root, err := q.Open(context.Background()); root != (Root{}) || !errors.Is(err, Unsupported) {
		t.Fatal("unsupported platform disclosed a scratch", root, err)
	}
}
