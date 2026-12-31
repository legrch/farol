//go:build !darwin && !linux

package handoff

import (
	"context"
	"errors"
	"testing"
)

func TestUnsupportedPlatformNeverOpens(t *testing.T) {
	ctx, roots := context.Background(), Roots{}
	refused := func(name string, absent bool, err error) {
		t.Helper()
		var failure *Failure
		if !absent || !errors.As(err, &failure) || failure.Code != Unavailable || failure.OutcomeUnknown {
			t.Fatalf("%s: absent=%v %v", name, absent, err)
		}
	}
	disk, err := openDisk(ctx, roots)
	refused("open", disk == nil, err)
}
