//go:build !darwin && !linux

package disk

import (
	"context"
	"testing"
)

func TestUnsupportedSystemOpensNoDisk(t *testing.T) {
	d, err := OpenNative(context.Background(), Root{})
	if d != nil || err == nil || err.Error() != "WORKSPACE_MUTATION_STORE_UNSUPPORTED" {
		t.Fatal(d, err)
	}
}
