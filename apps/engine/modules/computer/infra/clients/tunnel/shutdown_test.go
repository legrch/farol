//go:build unix

package tunnel

import (
	"slices"
	"syscall"
	"testing"
)

func TestStopSendsTermThenKillAndAsksUntilTheGroupIsGone(t *testing.T) {
	f := script(t, true, syscall.EPERM, nil, syscall.ESRCH)
	must(t, f.supervisor.Stop())
	want := []string{"TERM", "wait 500ms", "KILL", "reap",
		"ask " + syscall.EPERM.Error(), "ask <nil>", "ask " + syscall.ESRCH.Error()}
	if !slices.Equal(f.events, want) {
		t.Fatalf("events %q", f.events)
	}
	if f.supervisor.current != nil {
		t.Fatal("not released")
	}
	// The owner's close after it, however often, touches nothing.
	f.events = nil
	must(t, f.supervisor.Shutdown())
	must(t, f.supervisor.Shutdown())
	if len(f.events) != 0 {
		t.Fatalf("events %q", f.events)
	}
}
