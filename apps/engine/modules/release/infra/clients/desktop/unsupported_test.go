//go:build !darwin

package desktop

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestRunRefusesUnsupportedPlatform(t *testing.T) {
	for _, launch := range []func(string, []string, *os.File, *os.File, io.Writer) update.Ended{Run, New()} {
		var diagnostics bytes.Buffer
		if code := launch("", nil, nil, nil, &diagnostics).Code; code != 78 || diagnostics.String() != "desktop_launcher_unsupported\n" {
			t.Fatalf("code %d diagnostics %q", code, diagnostics.String())
		}
	}
}
