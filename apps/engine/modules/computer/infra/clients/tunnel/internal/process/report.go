//go:build unix

package process

import (
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"golang.org/x/sys/unix"
)

// The anchor reports on its first extra descriptor, one line about the client.
// The descriptor after it is the client's lock, which the anchor does not touch:
// the client and whatever it starts inherit it, so the lock stays taken while
// any of them lives, the anchor gone or not.
const (
	// ReportDescriptor is where the anchor finds the report.
	ReportDescriptor = 3
	reportExit       = "exit "
	reportSignal     = "signal "
	// ReportUnknown is the line of a client whose end is not known.
	ReportUnknown = "unknown"
)

// ExitReport is the line that says how the process of state ended.
func ExitReport(state *os.ProcessState) string {
	if state == nil {
		return ReportUnknown
	}
	status, ok := state.Sys().(syscall.WaitStatus)
	switch {
	case ok && status.Exited():
		return reportExit + strconv.Itoa(status.ExitStatus())
	case ok && status.Signaled() && unix.SignalName(status.Signal()) != "":
		return reportSignal + unix.SignalName(status.Signal())
	}
	return ReportUnknown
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
