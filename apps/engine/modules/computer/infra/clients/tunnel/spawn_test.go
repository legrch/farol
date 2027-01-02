//go:build unix

package tunnel

import (
	"errors"
	"reflect"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestSpawnClassifiesAStartThatRanNothing(t *testing.T) {
	_, err := spawn([]string{"/nonexistent/anchor"}, command{
		path:      "/bin/true",
		directory: "/",
	})
	if !errors.Is(err, errNotStarted) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
}

func TestSpawnLeadsAGroupAndReportsTheClientsEnd(t *testing.T) {
	h := newHarness(t, "exit")
	started, err := h.supervisor.system.spawn(h.supervisor.config.Anchor,
		h.supervisor.command(h.start.Executable.Path, []string{"run"}, 0))
	must(t, err)
	defer func() {
		_ = syscall.Kill(-started.group, syscall.SIGKILL)
		<-started.ended
		if anchor := started.reap(); !anchor.Exited || anchor.Signal != "SIGKILL" {
			t.Errorf("anchor: %+v", anchor)
		}
	}()
	group, err := syscall.Getpgid(started.group)
	must(t, err)
	if group != started.group {
		t.Fatalf("anchor %d in group %d", started.group, group)
	}
	exit := <-started.reports
	if !exit.Exited || exit.Code == nil || *exit.Code != 3 {
		t.Fatalf("report: %+v", exit)
	}
	select {
	case <-started.ended:
		t.Fatal("the anchor ended with its client")
	default:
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
