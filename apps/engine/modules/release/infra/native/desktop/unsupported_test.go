//go:build !darwin

package desktop

import (
	"bytes"
	"testing"
)

func TestRunRefusesUnsupportedPlatform(t *testing.T) {
	var diagnostics bytes.Buffer
	if code := Run("", nil, nil, nil, &diagnostics, nil); code != 78 || diagnostics.String() != "desktop_launcher_unsupported\n" {
		t.Fatalf("code %d diagnostics %q", code, diagnostics.String())
	}
}
