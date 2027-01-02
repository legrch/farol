//go:build unix

package tunnel

import (
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestStateIsDetached(t *testing.T) {
	code := 7
	original := &tunnel.Exit{
		Exited: true,
		Code:   &code,
	}
	copy := detached(original)
	*copy.Code = 9
	if *original.Code != 7 || detached(nil) != nil {
		t.Fatal("observation shares storage")
	}
}

// Running asks again about a collected group, and never signals it.
func TestStateNoticesALaterEndOfALostGroup(t *testing.T) {
	f := script(t, true, nil)
	if f.supervisor.Stop() == nil {
		t.Fatal("stopped")
	}
	f.run.lost, f.events, f.answers = true, nil, []error{nil, syscall.ESRCH}
	if !f.supervisor.State().Running || f.supervisor.State().Running {
		t.Fatal("running does not follow the group")
	}
	if len(f.signals()) != 0 {
		t.Fatalf("events %q", f.events)
	}
}
