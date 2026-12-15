package install

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestResolverReadsCurrentExecutable(t *testing.T) {
	path, err := resolveExecutable(context.Background(), os.Getpid())
	if err != nil || !filepath.IsAbs(path) {
		t.Fatalf("current executable unresolved: %q, %v", path, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if path, err := resolveExecutable(ctx, os.Getpid()); path != "" || code(err) != "INSTALL_PROCESS_OBSERVATION_UNKNOWN" {
		t.Fatalf("canceled resolve = %q, %v", path, err)
	}
}
