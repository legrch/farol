//go:build !darwin

package desktop

import (
	"io"
	"os"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func New() func(string, []string, *os.File, *os.File, io.Writer) update.Ended {
	return Run
}

func Run(_ string, _ []string, _ *os.File, _ *os.File, diagnostics io.Writer) update.Ended {
	_, _ = io.WriteString(diagnostics, "desktop_launcher_unsupported\n")
	return update.Ended{Code: 78}
}
