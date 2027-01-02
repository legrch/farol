package connector

import (
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// PollingState is what the tunnel client's own poll counters say.
type PollingState string

const (
	PollingUnknown   PollingState = "unknown"
	PollingRecent    PollingState = "recent"
	PollingStale     PollingState = "stale"
	PollingNoSuccess PollingState = "no_success"
)

// pollingFresh is how old, in milliseconds, the last successful poll of a
// recent client may be.
const pollingFresh = 90000

// JudgePolling reads the time of the last successful poll at now, both in
// milliseconds: nil was not reported and zero says that none succeeded. The age
// in seconds is nil where there is none. A time later than now is unknown.
func JudgePolling(last *uint64, now uint64) (PollingState, *uint64) {
	switch {
	case last == nil || *last > now:
		return PollingUnknown, nil
	case *last == 0:
		return PollingNoSuccess, nil
	}
	age := now - *last
	seconds := age / 1000
	if age > pollingFresh {
		return PollingStale, &seconds
	}
	return PollingRecent, &seconds
}

// names reports that the saved runtime is the one asked about and still belongs
// to the present folders and connector.
func (s Settings) names(runtime string) bool {
	saved := s.Connector.Runtime
	return saved != nil && saved.RuntimeGeneration == runtime &&
		saved.ComputerGeneration == s.Computer.Generation && saved.ConnectorGeneration == s.Connector.Generation
}

// AdmitHealth decides whether a check of runtime, as the window shows it, may
// sample the tunnel: only the ready runtime of this build and of the present
// settings is asked.
func AdmitHealth(settings Settings, buildID, runtime string) error {
	saved := settings.Connector.Runtime
	if saved == nil || saved.State != RuntimeReady || saved.BuildID != buildID || !settings.names(saved.RuntimeGeneration) {
		return domain.ErrConnectorAppNotReady
	}
	if saved.RuntimeGeneration != runtime {
		return domain.ErrConnectorAppChanged
	}
	return nil
}

// HealthSample is what one check of Runtime took of the tunnel: what was seen of
// its process, whether it said it is ready, and the runtime its poll counters
// were read of, empty where they were not read.
type HealthSample struct {
	Runtime string
	Seen    *TunnelObservation
	Ready   bool
	Polled  string
}

// JudgeHealth reads a sample against the settings as they stand after it. Nil is
// a healthy transport whose counters may be judged. RefusedAppChanged says that
// the sample is no evidence about the runtime; any other refusal is.
func JudgeHealth(settings Settings, sample HealthSample) error {
	ended := sample.Seen != nil && sample.Seen.State != tunnelRunning
	if !settings.names(sample.Runtime) || ended && sample.Seen.RuntimeGeneration != sample.Runtime {
		return domain.ErrConnectorAppChanged
	}
	switch TransportVerdict(sample.Seen, sample.Runtime, sample.Ready) {
	case TransportHealthy:
		if settings.Connector.Runtime.State != RuntimeReady || sample.Polled != sample.Runtime {
			return domain.ErrConnectorAppChanged
		}
		return nil
	case TransportExited:
		return domain.ErrConnectorExited
	case TransportUnknown:
		if ended {
			return domain.ErrConnectorUnknown
		}
	}
	return domain.ErrConnectorDoctor
}

// TunnelObservation is a terminal observation of one tunnel process; nil while
// nothing was seen.
type TunnelObservation struct {
	State             string `json:"state"`
	RuntimeGeneration string `json:"runtimeGeneration"`
}

// The states of a TunnelObservation.
const (
	tunnelRunning = "running"
	tunnelExited  = "exited"
	tunnelUnknown = "outcome_unknown"
)

// ObserveTunnel is what was seen of the process of runtime: whether it ended and
// whether its exit is known. Nil where no runtime is named.
func ObserveTunnel(runtime string, ended, exited bool) *TunnelObservation {
	switch {
	case runtime == "":
		return nil
	case exited:
		return &TunnelObservation{
			State:             tunnelExited,
			RuntimeGeneration: runtime,
		}
	case ended:
		return &TunnelObservation{
			State:             tunnelUnknown,
			RuntimeGeneration: runtime,
		}
	}
	return &TunnelObservation{
		State:             tunnelRunning,
		RuntimeGeneration: runtime,
	}
}

// Verdict is one passive transport sample.
type Verdict string

const (
	TransportHealthy     Verdict = "healthy"
	TransportUnreachable Verdict = "unreachable"
	TransportExited      Verdict = "exited"
	TransportUnknown     Verdict = "unknown"
)

// TransportVerdict reads a sample. An observation of another runtime or of
// unknown outcome is unknown, never unreachable: only a known exit or a failed
// health check may lead to recovery.
func TransportVerdict(terminal *TunnelObservation, runtimeGeneration string, healthy bool) Verdict {
	if terminal != nil {
		switch {
		case terminal.RuntimeGeneration != runtimeGeneration, terminal.State == tunnelUnknown:
			return TransportUnknown
		case terminal.State == tunnelExited:
			return TransportExited
		}
	}
	if healthy {
		return TransportHealthy
	}
	return TransportUnreachable
}

// SampleDelays are the waits before each observation of one supervision: a
// runtime that only fails its health check is asked again, later each time.
var SampleDelays = [...]time.Duration{0, time.Second, 5 * time.Second, 15 * time.Second}

// Move is what one observation asks of the supervision.
type Move uint8

const (
	// MoveLeave ends it: healthy, or no sample was taken and so no record and no
	// attempt is used.
	MoveLeave Move = iota + 1
	// MoveAgain asks again after the next delay.
	MoveAgain
	// MoveRecord saves the runtime as unknown.
	MoveRecord
	// MoveRecover stops the lost connector and starts it again.
	MoveRecover
)

// Judge reads observation number attempt, counted from zero, of SampleDelays.
// Anything it does not know is unknown, never a reason to recover.
func Judge(verdict Verdict, sampled bool, attempt int) Move {
	switch {
	case !sampled:
		return MoveLeave
	case verdict == TransportHealthy:
		return MoveLeave
	case verdict == TransportExited:
		return MoveRecover
	case verdict != TransportUnreachable:
		return MoveRecord
	case attempt >= len(SampleDelays)-1:
		return MoveRecover
	}
	return MoveAgain
}

// SupervisedLimit bounds the runtimes one process ever acts on. A full record
// refuses new effects rather than forget that one was used.
const SupervisedLimit = 64

// A runtime that keeps being lost is not started again without end.
const (
	RestartLimit  = 3
	restartWindow = 10 * time.Minute
)

// Restarts are the times of the starts that Farol made of a lost connector, in
// milliseconds, the earliest first and zero where there is none.
type Restarts [RestartLimit]int64

// Supervision counts what the observations of the transport may still do. Sleep
// expires an observation; Stop, a settings change, and Quit also end
// what an admitted recovery may continue. Each runtime is acted on once. The
// zero value supervises and has used nothing.
type Supervision struct {
	revision     uint64
	cancellation uint64
	suspended    bool
	closed       bool
	used         map[string]bool
	restarted    []time.Time
}

// Epoch names what one observation started under.
type Epoch struct {
	revision     uint64
	cancellation uint64
}

// Epoch is the present one.
func (s *Supervision) Epoch() Epoch {
	return Epoch{s.revision, s.cancellation}
}

// Current reports that nothing expired the observation made under epoch.
func (s *Supervision) Current(epoch Epoch) bool {
	return !s.closed && !s.suspended && s.revision == epoch.revision
}

// Admitted reports that a recovery begun under epoch may still go on, once this
// process is awake again.
func (s *Supervision) Admitted(epoch Epoch) bool {
	return !s.closed && s.cancellation == epoch.cancellation
}

// Suspended reports a sleeping host, Closed the end of the supervision.
func (s *Supervision) Suspended() bool { return s.suspended }

// Closed reports that nothing is observed any more.
func (s *Supervision) Closed() bool { return s.closed }

// Fresh reports a runtime that may still be acted on.
func (s *Supervision) Fresh(key string) bool {
	return len(s.used) < SupervisedLimit && !s.used[key]
}

// Restart takes one of the starts a recovery may still make at now: at most
// RestartLimit within restartWindow. A refused one is not counted.
func (s *Supervision) Restart(now time.Time) bool {
	s.restarted = slices.DeleteFunc(s.restarted, func(at time.Time) bool { return now.Sub(at) >= restartWindow })
	if len(s.restarted) >= RestartLimit {
		return false
	}
	s.restarted = append(s.restarted, now)
	return true
}

// Restarts are the starts taken, for the process after this one.
func (s *Supervision) Restarts() Restarts {
	var taken Restarts
	for number, at := range s.restarted {
		taken[number] = at.UnixMilli()
	}
	return taken
}

// Inherit counts the starts that the processes before this one took, before any
// is taken here. A clock that was set back makes none of them later than now.
func (s *Supervision) Inherit(taken Restarts, now time.Time) {
	s.restarted = nil
	for _, at := range taken {
		if at != 0 {
			s.restarted = append(s.restarted, time.UnixMilli(min(at, now.UnixMilli())))
		}
	}
}

// Spend takes the one action on a runtime; false where it was taken already or
// the record is full.
func (s *Supervision) Spend(key string) bool {
	if !s.Fresh(key) {
		return false
	}
	if s.used == nil {
		s.used = map[string]bool{}
	}
	s.used[key] = true
	return true
}

// Invalidate ends what was observed and what an admitted recovery may continue.
func (s *Supervision) Invalidate() {
	s.revision++
	s.cancellation++
}

// Suspend expires what was observed and keeps the admitted recovery.
func (s *Supervision) Suspend() {
	s.suspended = true
	s.revision++
}

// Resume observes again.
func (s *Supervision) Resume() {
	s.suspended = false
}

// Close ends the supervision.
func (s *Supervision) Close() {
	s.closed = true
	s.Invalidate()
}
