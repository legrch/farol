//go:build unix

package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// What is reported about one tunnel's lifetime. A report is a fact for the
// operations log: it can change no start, stop or ownership. The phase is the
// one at the moment of the report.

// lifetime is what reports are tagged with and counted by, guarded by
// Supervisor.mutex.
type lifetime struct {
	phase    string
	reported map[string]bool
	forced   bool
	// announced is the number of reports when a stop was announced, -1 while
	// none is.
	announced int
}

func newLifetime() lifetime {
	return lifetime{phase: client.TunnelStartup, reported: map[string]bool{}, announced: -1}
}

func (s *Supervisor) report(r *run, report client.TunnelReport) {
	if s.config.Report == nil {
		return
	}
	s.mutex.Lock()
	key := report.Source + ":" + report.Event
	seen := r.life.reported[key]
	r.life.reported[key] = true
	report.Phase, report.RuntimeGeneration, report.Forced = r.life.phase, r.generation, r.life.forced
	s.mutex.Unlock()
	if !seen {
		s.config.Report(report)
	}
}

// reportClient says what the anchor said of the client, or that it said nothing.
func (s *Supervisor) reportClient(r *run, said bool, exit client.TunnelExit) {
	switch {
	case !said:
		s.report(r, client.TunnelReport{Source: client.TunnelAnchorSource, Event: "disconnect", Code: "CONNECTOR_IPC_DISCONNECTED", Unknown: true})
	case !exit.Exited:
		s.report(r, client.TunnelReport{Source: client.TunnelClientSource, Event: "error", Code: "CONNECTOR_TUNNEL_ERROR", Unknown: true})
	default:
		s.report(r, client.TunnelReport{Source: client.TunnelClientSource, Event: "exit", Code: "CONNECTOR_TUNNEL_EXIT", ExitCode: detached(&exit).Code, Signal: exit.Signal})
	}
}

// reportReaped says that the anchor of a tunnel being closed was collected,
// and how it was seen to end. That a KILL was sent is Forced, not its end.
func (s *Supervisor) reportReaped(r *run, ended client.TunnelExit) {
	s.mutex.Lock()
	closing := r.life.phase == client.TunnelClosing
	s.mutex.Unlock()
	if closing {
		s.report(r, client.TunnelReport{Source: client.TunnelAnchorSource, Event: "close", Code: "CONNECTOR_ANCHOR_CLOSE",
			Unknown: !ended.Exited, ExitCode: ended.Code, Signal: ended.Signal})
	}
}

// reportUnconfirmed says that the group of a tunnel may still run.
func (s *Supervisor) reportUnconfirmed(r *run) {
	s.report(r, client.TunnelReport{Source: client.TunnelAnchorSource, Event: "cleanup-unknown", Code: "CONNECTOR_STOP_UNCONFIRMED", Unknown: true})
}

func (s *Supervisor) phase(r *run, phase string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	r.life.phase = phase
}

// Closing annotates the current active tunnel for a stop the desktop is about
// to make, or takes the annotation back.
func (s *Supervisor) Closing(announce bool) {
	s.mutex.Lock()
	r := s.current
	if r == nil {
		s.mutex.Unlock()
		return
	}
	if announce {
		if r.life.phase == client.TunnelActive {
			r.life.phase, r.life.announced = client.TunnelClosing, len(r.life.reported)
		}
		s.mutex.Unlock()
		return
	}
	before := r.life.announced
	if before < 0 {
		s.mutex.Unlock()
		return
	}
	r.life.phase, r.life.announced = client.TunnelActive, -1
	seen := len(r.life.reported) != before
	if seen {
		r.life.phase = client.TunnelClosing
	}
	s.mutex.Unlock()
	if seen {
		s.reportUnconfirmed(r)
		s.phase(r, client.TunnelActive)
	}
}
