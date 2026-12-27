//go:build linux && farol_linux_desk

package trace

import (
	"encoding/json"
	"errors"
	"net/url"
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
// kills this process there when its kill file says exactly that line. With "hold "
// before the line it stops the process there, until somebody continues it.
func Step(name string) {
	steps.Lock()
	defer steps.Unlock()
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	if command == "serve" {
		// The engine lives as long as its app, so a place in it names the launch.
		command += os.Getenv("DESK_RUN")
	}
	steps.seen[name]++
	line := command + " " + name + " " + strconv.Itoa(steps.seen[name])
	if err := appendLine(filepath.Join(root(), "trace"), line); err != nil {
		panic(err)
	}
	wanted := filepath.Join(root(), "kill")
	data, err := os.ReadFile(wanted)
	if err != nil {
		return
	}
	switch strings.TrimSpace(string(data)) {
	case line:
		if os.Remove(wanted) == nil {
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
	case "hold " + line:
		if os.Remove(wanted) == nil {
			_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
		}
	}
}

// Cut says that the machine's GitHub ends every archive in its middle.
func Cut() bool {
	_, err := os.Lstat(filepath.Join(root(), "cut"))
	return err == nil
}

// Answer is the machine's GitHub: the content that stands for an address, and
// whether there is one. Every question is written down.
func Answer(address string) ([]byte, bool, error) {
	if err := appendLine(filepath.Join(root(), "requests"), address); err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(filepath.Join(root(), "github", url.QueryEscape(address)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return data, err == nil, err
}

// Home is the owner's home folder on the machine.
func Home() string { return filepath.Join(root(), "home") }

// Opened records what would have been asked of /usr/bin/open: the suite starts
// the app as LaunchServices would.
func Opened(arguments []string) error {
	data, err := json.Marshal(arguments)
	if err != nil {
		return err
	}
	return appendLine(filepath.Join(root(), "opened"), string(data))
}
