//go:build !darwin

package desktop

import (
	"io"
	"os"
)

func Run(_ string, _ []string, _ *os.File, _ *os.File, diagnostics io.Writer) int {
	_, _ = io.WriteString(diagnostics, "desktop_launcher_unsupported\n")
	return 78
}
