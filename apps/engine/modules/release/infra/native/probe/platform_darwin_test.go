//go:build darwin

package probe

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"os"
	"testing"
	"time"
)

// Darwin is the qualified platform: the constructed probe reaches the fixed
// native observation instead of refusing as unsupported.
func TestDarwinProbeObservesTheCurrentProcess(t *testing.T) {
	ctx := context.Background()
	p, err := New(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Observe(ctx, time.Now().Add(3*time.Second))
	if err != nil || got.Presence != client.ProcessPresent || got.Start == "" {
		t.Fatalf("observation = %+v, %v", got, err)
	}
	if err := p.Join(); err != nil {
		t.Fatal(err)
	}
}
