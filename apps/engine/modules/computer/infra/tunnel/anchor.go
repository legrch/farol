//go:build unix

package tunnel

import (
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// executable resolves the engine once for both the anchor and the MCP server.
var executable = sync.OnceValues(os.Executable)

// Executable returns the cached engine path and its original lookup error.
func Executable() (string, error) {
	return executable()
}

// Program leaves the program empty on lookup failure so the start refuses it.
func Program() string {
	return program(executable)
}

func program(executable func() (string, error)) string {
	path, err := executable()
	if err != nil {
		return ""
	}
	return path
}

// AnchorCommand is the backend's mode that runs Anchor.
const AnchorCommand = "tunnel-anchor"

// The anchor reports on its first extra descriptor, one line about the client.
// The descriptor after it is the client's lock, which the anchor does not touch:
// the client and whatever it starts inherit it, so the lock stays taken while
// any of them lives, the anchor gone or not.
const (
	reportDescriptor = 3
	reportExit       = "exit "
	reportSignal     = "signal "
	reportUnknown    = "unknown"
)

// Anchor is the whole program of the anchor process. arguments are the
// tunnel-client path and its arguments; the client gets the anchor's
// environment and working directory and no streams. The anchor ends by killing
// its own group, so it returns an exit status only when it refused to run or
// that kill failed.
func Anchor(arguments []string) int {
	// Only a group leader may end "its" group: anywhere else that group is the
	// caller's.
	if len(arguments) == 0 || syscall.Getpgrp() != os.Getpid() {
		return 2
	}
	// Handlers, not an ignored disposition, which the client would inherit.
	// Signals nobody receives are dropped.
	ignored := make(chan os.Signal, 1)
	signal.Notify(ignored, syscall.SIGTERM, syscall.SIGINT)
	// The client must not hold the report open, or its end would hide ours.
	syscall.CloseOnExec(reportDescriptor)
	report := os.NewFile(reportDescriptor, "tunnel-report")
	client := exec.Command(arguments[0], arguments[1:]...)
	if err := client.Start(); err != nil {
		_, _ = io.WriteString(report, reportUnknown+"\n")
	} else {
		go func() {
			_ = client.Wait()
			_, _ = io.WriteString(report, exitReport(client.ProcessState)+"\n")
		}()
		// Ends when the owner closes the pipe or is gone.
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
	if syscall.Kill(-os.Getpid(), syscall.SIGKILL) == nil {
		// The kill of one's own process is not instant; do not race it with
		// an exit status.
		time.Sleep(time.Second)
	}
	return 1
}

func exitReport(state *os.ProcessState) string {
	if state == nil {
		return reportUnknown
	}
	status, ok := state.Sys().(syscall.WaitStatus)
	switch {
	case ok && status.Exited():
		return reportExit + strconv.Itoa(status.ExitStatus())
	case ok && status.Signaled() && unix.SignalName(status.Signal()) != "":
		return reportSignal + unix.SignalName(status.Signal())
	}
	return reportUnknown
}
