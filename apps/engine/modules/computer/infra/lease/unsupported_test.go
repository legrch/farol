//go:build !darwin

package lease

import (
	"context"
	"errors"
	"testing"

	leasedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/lease"
)

func TestUnsupportedPlatformNeverSuppliesAnAnchor(t *testing.T) {
	if anchor, err := New().Acquire(context.Background()); anchor != nil || err == nil {
		t.Fatal(anchor, err)
	}
	native := newNative()
	_, rootErr := native.openRoot()
	_, openErr := native.openAt(3, "Data")
	_, statErr := native.stat(3)
	_, mountErr := native.mount(3)
	_, metadataErr := native.metadata(context.Background(), "/")
	_, epochErr := native.epoch(context.Background())
	for name, err := range map[string]error{"root": rootErr, "open": openErr, "stat": statErr, "mount": mountErr, "metadata": metadataErr, "epoch": epochErr, "close": native.close(3)} {
		var failure *leasedomain.Failure
		if !errors.As(err, &failure) || failure.Code != "WORKSPACE_ANCHOR_UNSUPPORTED" {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
