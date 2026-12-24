package signature

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// The real tool over a file Apple signed and over one nobody signed. Neither is
// OpenAI's, and neither is run.
func TestTheSystemToolTrustsNeitherAppleNorAnUnsignedFile(t *testing.T) {
	apple := New().Inspect(context.Background(), "/bin/ls")
	if !apple.Verified || apple.Trusted || codex.Classify(apple) == codex.SignedByOpenAI {
		t.Fatalf("%+v", apple)
	}
	script := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if unsigned := New().Inspect(context.Background(), script); unsigned != (codex.Inspection{}) {
		t.Fatalf("%+v", unsigned)
	}
}

func TestToolOutputIsBounded(t *testing.T) {
	var output bounded
	if _, err := output.Write(make([]byte, maximumOutput)); err != nil || output.over {
		t.Fatal(err)
	}
	if n, err := output.Write([]byte("x")); err != nil || n != 1 || !output.over || output.Len() != maximumOutput {
		t.Fatal(n, err, output.Len())
	}
}
