package install

import (
	"context"
	"errors"
	"testing"
)

// A canceled context refuses before ps starts, so nothing runs here.
func TestProcessesRefuseWithoutProcessWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if output, err := (Processes{}).List(ctx); !errors.Is(err, context.Canceled) || output != nil {
		t.Fatalf("inventory = %q, %v", output, err)
	}
	if path, err := (Processes{}).Resolve(ctx, 1); path != "" || err == nil {
		t.Fatalf("resolve = %q, %v", path, err)
	}
}
