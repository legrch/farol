//go:build linux && farol_linux_desk

package trace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// On is true only in a desk build.
const On = true

var steps = struct {
	sync.Mutex
	seen map[string]int
}{seen: map[string]int{}}

// root is the disposable machine: the nearest folder above this executable that
// holds desk.json. A desk binary outside one has no business running.
var root = sync.OnceValue(func() string {
	executable, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return above(filepath.Dir(executable))
})

func above(directory string) string {
	for ; directory != filepath.Dir(directory); directory = filepath.Dir(directory) {
		if _, err := os.Lstat(filepath.Join(directory, "desk.json")); err == nil {
			return directory
		}
	}
	panic("desk build outside a disposable tree")
}

func appendLine(file, line string) error {
	out, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = out.WriteString(line + "\n")
	if closed := out.Close(); err == nil {
		err = closed
	}
	return err
}

// Step appends "<command> <name> <occurrence>" to the machine's trace, and
// kills this process there when its kill file says exactly that line.
func Step(name string) {
	steps.Lock()
	defer steps.Unlock()
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	steps.seen[name]++
	line := command + " " + name + " " + strconv.Itoa(steps.seen[name])
	if err := appendLine(filepath.Join(root(), "trace"), line); err != nil {
		panic(err)
	}
	wanted := filepath.Join(root(), "kill")
	if data, err := os.ReadFile(wanted); err == nil && strings.TrimSpace(string(data)) == line {
		if os.Remove(wanted) == nil {
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
	}
}

// Opened records what would have been asked of /usr/bin/open: the suite starts
// the app as LaunchServices would.
func Opened(arguments []string) error {
	data, err := json.Marshal(arguments)
	if err != nil {
		return err
	}
	return appendLine(filepath.Join(root(), "opened"), string(data))
}
