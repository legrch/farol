//go:build unix

package process

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// ErrNotStarted is a start that certainly ran nothing. Any other error of a
// spawn leaves open whether something runs.
var ErrNotStarted = failure.New(failure.Refused, clientport.TunnelStartFailed)

// Process is one started anchor and its group. The group number stays ours
// until Reap.
type Process struct {
	Group int
	// Reports carries at most one observation of the client.
	Reports <-chan tunnel.Exit
	// Ended closes when the anchor has ended; it is then not yet reaped.
	Ended <-chan struct{}
	// Reap collects the ended anchor, gives the group number back and says how
	// the anchor was seen to end.
	Reap func() tunnel.Exit
}

// Spawn starts the anchor command in a new group and hands it the client
// command to run.
func Spawn(anchor []string, run Command) (*Process, error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, ErrNotStarted
	}
	arguments := append(append(append([]string{}, anchor[1:]...), run.Path), run.Arguments...)
	start := exec.Command(anchor[0], arguments...)
	start.Dir, start.Env = run.Directory, run.Environment
	// The report's descriptor, then the lock's; a command without a lock has
	// none there.
	start.ExtraFiles = []*os.File{write, run.Lock}
	start.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The pipe stays open until Reap. It closes when this process is lost,
	// and the anchor then ends the group.
	if _, err = start.StdinPipe(); err == nil {
		err = start.Start()
	}
	_ = write.Close()
	if err != nil {
		_ = read.Close()
		return nil, ErrNotStarted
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
	return &Process{
		Group:   start.Process.Pid,
		Reports: reports,
		Ended:   ended,
		Reap: func() tunnel.Exit {
			_ = start.Wait()
			return parseReport(ExitReport(start.ProcessState))
		},
	}, nil
}
