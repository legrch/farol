//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/pkg/limit"
)

const (
	listingBound = 10 * time.Second
	listingBytes = 64 << 20
)

var (
	errProcesses  = errors.New("the processes cannot be listed")
	errIncomplete = errors.New("the listing misses this process")
)

// Used lists what the processes of this user hold open and every command line.
func (r *root) Used(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, listingBound)
	defer cancel()
	paths, err := r.system.used(ctx, r.profile())
	if err != nil {
		return nil, errors.Join(errProcesses, err)
	}
	return paths, nil
}

// output is all that a program prints.
func output(command *exec.Cmd) ([]byte, error) {
	command.WaitDelay = time.Second
	out, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	// What the program started may still hold the other end.
	command.Cancel = func() error { return errors.Join(command.Process.Kill(), out.Close()) }
	if err := command.Start(); err != nil {
		return nil, err
	}
	data, err := limit.Read(out, listingBytes)
	if err != nil {
		err = errors.Join(err, command.Process.Kill())
	}
	return data, errors.Join(err, command.Wait())
}

// listed is what lsof, in its form of one field a line, and ps say, one entry a
// line. A listing without this very process proves nothing.
func listed(open, commands []byte, self int) ([]string, error) {
	paths, complete := strings.Split(string(commands), "\n"), false
	for line := range strings.Lines(string(open)) {
		line = strings.TrimSuffix(line, "\n")
		complete = complete || line == "p"+strconv.Itoa(self)
		if name, ok := strings.CutPrefix(line, "n"); ok {
			paths = append(paths, name)
		}
	}
	if !complete {
		return nil, errIncomplete
	}
	return paths, nil
}
