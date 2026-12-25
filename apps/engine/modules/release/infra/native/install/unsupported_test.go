//go:build !darwin

package install

import (
	"context"
	"testing"
)

func TestResolverIsUnsupported(t *testing.T) {
	if path, err := resolveExecutable(context.Background(), 1); path != "" || code(err) != "INSTALL_PLATFORM_UNSUPPORTED" {
		t.Fatalf("resolve = %q, %v", path, err)
	}
}
