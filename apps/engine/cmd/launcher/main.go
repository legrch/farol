// The packaged app keeps its original executable while it supervises Electron.
package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/legrch/farol/apps/engine/boot/launcher"
)

func init() {
	runtime.LockOSThread()
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, in, out, diagnostics *os.File) int {
	path, err := os.Executable()
	if err == nil {
		contents := filepath.Dir(filepath.Dir(path))
		backend := filepath.Join(contents, "Resources", "app", "farol-backend")
		// Check the backend before starting Electron without running it.
		if _, err = exec.LookPath(backend); err == nil {
			return launcher.New(backend).Run(args, in, out, diagnostics)
		}
	}
	_, _ = diagnostics.WriteString("farol_launcher_failed: " + err.Error() + "\n")
	if errors.Is(err, fs.ErrNotExist) {
		return 127
	}
	return 126
}
