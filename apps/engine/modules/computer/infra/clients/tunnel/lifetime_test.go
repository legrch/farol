//go:build unix

package tunnel

import (
	"slices"
	"sync"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// reports collects what a harness's supervisor says.
type reports struct {
	mutex sync.Mutex
	list  []tunnel.Report
}

func reported(h *harness) *reports {
	r := &reports{}
	h.supervisor.config.Report = func(report tunnel.Report) {
		r.mutex.Lock()
		defer r.mutex.Unlock()
		r.list = append(r.list, report)
	}
	return r
}

func (r *reports) all() []tunnel.Report {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return slices.Clone(r.list)
}

// said is each report as its source, event and phase.
func (r *reports) said() []string {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	said := []string{}
	for _, report := range r.list {
		said = append(said, report.Source+" "+report.Event+" "+report.Phase)
	}
	slices.Sort(said)
	return said
}

func TestReportsFollowTheTunnelsEnd(t *testing.T) {
	h := newHarness(t, "leave")
	said := reported(h)
	h.ready()
	generation := h.supervisor.State().RuntimeGeneration
	h.write("leave", "")
	if !eventually(func() bool { return len(said.said()) == 1 }) {
		t.Fatal(said.said())
	}
	exit := said.list[0]
	if exit.Source != tunnel.ClientSource || exit.Event != "exit" || exit.Code != "CONNECTOR_TUNNEL_EXIT" || exit.Unknown ||
		exit.Phase != tunnel.Active || exit.RuntimeGeneration != generation || exit.ExitCode == nil || *exit.ExitCode != 7 {
		t.Fatalf("exit: %+v", exit)
	}
}

func TestReportsOfAStopAreClosing(t *testing.T) {
	h := newHarness(t, "ready")
	said := reported(h)
	h.ready()
	must(t, h.supervisor.Stop())
	want := []string{"connector-anchor close closing", "connector-tunnel exit closing"}
	if !eventually(func() bool { return slices.Equal(said.said(), want) }) {
		t.Fatal(said.said())
	}
}

func TestReportsAnExitBeforeReadinessAsStartup(t *testing.T) {
	h := newHarness(t, "exit")
	said := reported(h)
	_, err := h.run()
	must(t, err)
	if !eventually(func() bool { return slices.Contains(said.said(), "connector-tunnel exit startup") }) {
		t.Fatal(said.said())
	}
}

// The cleanup of a failed start may begin before the exit is reported.
func TestAnExitKeepsThePhaseItWasSeenIn(t *testing.T) {
	f := script(t, true, syscall.ESRCH)
	var said []tunnel.Report
	f.supervisor.config.Report = func(report tunnel.Report) { said = append(said, report) }
	f.run.life = newLifetime()
	seen := f.run.life.phase
	f.supervisor.phase(f.run, tunnel.Closing)
	f.supervisor.reportClient(f.run, seen, true, tunnel.Exit{Exited: true})
	if len(said) != 1 || said[0].Phase != tunnel.Startup {
		t.Fatal(said)
	}
}

// An announced stop that does not happen leaves what was seen meanwhile
// unconfirmed, and says nothing when nothing was seen.
func TestClosingAnnouncesAStop(t *testing.T) {
	h := newHarness(t, "leave")
	said := reported(h)
	h.supervisor.Closing(true)
	h.supervisor.Closing(false)
	h.ready()
	h.supervisor.Closing(true)
	h.supervisor.Closing(false)
	if got := said.said(); len(got) != 0 {
		t.Fatal(got)
	}
	h.supervisor.Closing(true)
	h.write("leave", "")
	if !eventually(func() bool { return len(said.said()) == 1 }) {
		t.Fatal(said.said())
	}
	h.supervisor.Closing(false)
	want := []string{"connector-anchor cleanup-unknown closing", "connector-tunnel exit closing"}
	if got := said.said(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// The anchor's end is what was seen of it, never the KILL that was sent.
func TestTheAnchorsCloseTellsWhatWasObserved(t *testing.T) {
	code := 3
	for _, ended := range []tunnel.Exit{{Exited: true, Signal: "SIGKILL"}, {Exited: true, Signal: "SIGTERM"}, {Exited: true, Code: &code}, {}} {
		f := script(t, true, syscall.ESRCH)
		var said []tunnel.Report
		f.supervisor.config.Report = func(report tunnel.Report) { said = append(said, report) }
		f.run.life = newLifetime()
		f.run.process.reap = func() tunnel.Exit { return ended }
		must(t, f.supervisor.Stop())
		if len(said) != 1 || said[0].Event != "close" || said[0].Unknown == ended.Exited || said[0].Signal != ended.Signal ||
			said[0].ExitCode != ended.Code || !said[0].Forced {
			t.Fatalf("%+v: %+v", ended, said)
		}
	}
}
