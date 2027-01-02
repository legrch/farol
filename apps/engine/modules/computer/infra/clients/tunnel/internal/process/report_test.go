//go:build unix

package process

import (
	"os/exec"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestExitReportNamesTheClientsEnd(t *testing.T) {
	for script, want := range map[string]string{
		"exit 5":        "exit 5",
		"kill -KILL $$": "signal SIGKILL",
	} {
		command := exec.Command("/bin/sh", "-c", script)
		_ = command.Run()
		if got := ExitReport(command.ProcessState); got != want {
			t.Errorf("%q: %q", script, got)
		}
	}
	if ExitReport(nil) != ReportUnknown {
		t.Fatal("no state is not unknown")
	}
}

func TestParseReportAdmitsOnlyExactLines(t *testing.T) {
	zero, seven := 0, 7
	for line, want := range map[string]tunnel.Exit{
		"exit 0":         {Exited: true, Code: &zero},
		"exit 7":         {Exited: true, Code: &seven},
		"signal SIGKILL": {Exited: true, Signal: "SIGKILL"},
		"signal SIGTERM": {Exited: true, Signal: "SIGTERM"},
		"exit -1":        {},
		"exit 07":        {},
		"exit +7":        {},
		"exit ":          {},
		"signal KILL":    {},
		"signal ":        {},
		"unknown":        {},
		"":               {},
		"exited":         {},
	} {
		if got := parseReport(line); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v", line, got)
		}
	}
}
