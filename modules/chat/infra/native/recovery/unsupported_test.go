//go:build !darwin && !linux

package recovery

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

func TestNamespacesAndTaskAreUnsupported(t *testing.T) {
	if err := Namespaces(context.Background(), profile.Root{}, profile.Root{}, profile.Root{}, 1); !errors.Is(err, profile.Unsupported) {
		t.Fatal(err)
	}
	if err := WithTask(context.Background(), profile.Root{}, func() error { t.Fatal("visited"); return nil }); !errors.Is(err, profile.Unsupported) {
		t.Fatal(err)
	}
}
