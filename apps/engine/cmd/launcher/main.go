// The executable of the packaged app. It becomes the engine beside it, which
// holds the desktop's lifetime. It is a program and not a script because a
// signature of a script does not survive a ZIP.
package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const packaged = "ELECTRON_FORCE_IS_PACKAGED="

func main() {
	os.Exit(become(os.Executable, os.Args[1:], os.Environ()))
}

// become replaces this process with the engine of the bundle that holds the
// executable: the process ID, the open files and the exit code stay one. It
// returns only when it could not, with the exit code a shell has for that.
func become(executable func() (string, error), args, env []string) int {
	path, err := executable()
	if err == nil {
		contents := filepath.Dir(filepath.Dir(path))
		backend := filepath.Join(contents, "Resources", "app", "farol-backend")
		err = syscall.Exec(backend, append([]string{backend, "run-desktop-launcher"}, args...), environment(env))
	}
	_, _ = os.Stderr.WriteString("farol_launcher_failed: " + err.Error() + "\n")
	if errors.Is(err, fs.ErrNotExist) {
		return 127
	}
	return 126
}

func environment(env []string) []string {
	result := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, packaged) {
			result = append(result, entry)
		}
	}
	return append(result, packaged+"true")
}
