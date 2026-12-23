//go:build unix

package tunnel

import (
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/client"
)

// reports collects what a harness's supervisor says.
type reports struct {
	mutex sync.Mutex
	list  []client.TunnelReport
}

func reported(h *harness) *reports {
	r := &reports{}
	h.supervisor.config.Report = func(report client.TunnelReport) {
		r.mutex.Lock()
		defer r.mutex.Unlock()
		r.list = append(r.list, report)
	}
	return r
}

func (r *reports) all() []client.TunnelReport {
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
	if exit.Source != client.TunnelClientSource || exit.Event != "exit" || exit.Code != "CONNECTOR_TUNNEL_EXIT" || exit.Unknown ||
		exit.Phase != client.TunnelActive || exit.RuntimeGeneration != generation || exit.ExitCode == nil || *exit.ExitCode != 7 {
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
