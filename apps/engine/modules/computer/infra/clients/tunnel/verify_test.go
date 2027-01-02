//go:build unix

package tunnel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
)

func TestVerifyAnswersForTheSelectedFile(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	file := filepath.Join(directory, "tunnel-client")
	must(t, os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755))
	selected := tunnel.Executable{
		Path:   file,
		SHA256: digestOf(t, file),
	}
	must(t, (&Client{}).Verify(context.Background(), selected))
	selected.SHA256 = strings.Repeat("0", 64)
	if err := (&Client{}).Verify(context.Background(), selected); !errors.Is(err, executable.ErrSelectionStale) {
		t.Fatal(err)
	}
}
