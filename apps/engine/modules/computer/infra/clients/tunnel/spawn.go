//go:build unix

package tunnel

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// errNotStarted is a start that certainly ran nothing. Any other error of a
// spawn leaves open whether something runs.
var errNotStarted = failure.New(failure.Refused, clientport.TunnelStartFailed)

// process is one started anchor and its group. The group number stays ours
// until reap.
type process struct {
	group int
	// reports carries at most one observation of the client.
	reports <-chan tunnel.Exit
	// ended closes when the anchor has ended; it is then not yet reaped.
	ended <-chan struct{}
	// reap collects the ended anchor, gives the group number back and says how
	// the anchor was seen to end.
	reap func() tunnel.Exit
}

// spawn starts the anchor command in a new group and hands it the client
// command to run.
func spawn(anchor []string, run command) (*process, error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, errNotStarted
	}
	arguments := append(append(append([]string{}, anchor[1:]...), run.path), run.arguments...)
	start := exec.Command(anchor[0], arguments...)
	start.Dir, start.Env = run.directory, run.environment
	// The report's descriptor, then the lock's; a command without a lock has
	// none there.
	start.ExtraFiles = []*os.File{write, run.lock}
	start.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The pipe stays open until reap. It closes when this process is lost,
	// and the anchor then ends the group.
	if _, err = start.StdinPipe(); err == nil {
		err = start.Start()
	}
	_ = write.Close()
	if err != nil {
		_ = read.Close()
		return nil, errNotStarted
	}
	reports, ended := make(chan tunnel.Exit, 1), make(chan struct{})
	go func() {
		defer close(ended)
		defer read.Close()
		reader := bufio.NewReaderSize(read, 64)
		if line, err := reader.ReadSlice('\n'); err == nil {
			reports <- parseReport(strings.TrimSuffix(string(line), "\n"))
		}
		_, _ = io.Copy(io.Discard, reader)
	}()
	return &process{
		group:   start.Process.Pid,
		reports: reports,
		ended:   ended,
		reap: func() tunnel.Exit {
			_ = start.Wait()
			return parseReport(exitReport(start.ProcessState))
		},
	}, nil
}

// parseReport admits only the exact lines of the anchor; anything else says
// that the client's end is unknown.
func parseReport(line string) tunnel.Exit {
	if value, ok := strings.CutPrefix(line, reportExit); ok {
		if code, err := strconv.Atoi(value); err == nil && code >= 0 && strconv.Itoa(code) == value {
			return tunnel.Exit{
				Exited: true,
				Code:   &code,
			}
		}
	}
	if name, ok := strings.CutPrefix(line, reportSignal); ok && unix.SignalNum(name) != 0 {
		return tunnel.Exit{
			Exited: true,
			Signal: name,
		}
	}
	return tunnel.Exit{}
}
