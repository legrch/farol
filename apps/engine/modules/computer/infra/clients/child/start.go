//go:build darwin || linux

package child

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/pkg/profile"
)

// owner is who a profile's sessions belong to. A profile has one owner,
// whoever hosts it, so this is the desktop's.
const owner = "owner-desktop"

// Start starts the engine as the desktop starts one: a fresh session. It has a
// process group of its own, so that a terminal's signal reaches only the host,
// and its input is a pipe whose only other end is the host's, so that a killed
// host ends it.
func (e Client) Start(launch clientport.EngineLaunch) (clientport.Engine, error) {
	executable := e.Executable
	if executable == "" {
		var err error
		if executable, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	input, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	read, output, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, input.Close(), write.Close())
	}
	said := &diagnostics{out: launch.Diagnostics}
	command := exec.Command(executable, "serve", "--startup-mode=fresh",
		"--host-lifetime="+profile.NewID(), "--child-launch="+profile.NewID(),
		"--state-directory="+launch.StateDirectory, "--owner="+owner, "--home="+launch.Home)
	command.Env = environment(os.Environ())
	command.Stdin, command.Stdout, command.Stderr = input, output, said
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.WaitDelay = leftover
	err = command.Start()
	// The child has its own copies of these ends, or there is no child.
	_, _ = input.Close(), output.Close()
	if err != nil {
		return nil, errors.Join(err, write.Close(), read.Close())
	}
	child := &engine{
		buildID: e.BuildID,
		command: command,
		input:   write,
		said:    said,
		nonce:   profile.NewID(),
		temp:    filepath.Clean(os.TempDir()),
		frames:  make(chan []byte),
		closed:  make(chan struct{}),
		exited:  make(chan struct{}),
	}
	go child.receive(read)
	go child.wait(read)
	return child, nil
}

// environment is the host's own for its engine. The engine asks GitHub itself
// and trusts only the machine's authorities, so it is told of no others, as the
// desktop does.
func environment(own []string) []string {
	return slices.DeleteFunc(slices.Clone(own), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "SSL_CERT_FILE" || name == "SSL_CERT_DIR"
	})
}
