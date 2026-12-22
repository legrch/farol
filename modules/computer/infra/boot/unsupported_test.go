//go:build !darwin && !linux

package boot

import (
	"context"
	"errors"
	"testing"
)

func TestUnsupportedPlatformNeverSuppliesABootIdentity(t *testing.T) {
	if raw, err := readKernelBootUUID(); raw != "" || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("%q %v", raw, err)
	}
	if id, err := New().Current(context.Background()); id != "" || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("%q %v", id, err)
	}
}
