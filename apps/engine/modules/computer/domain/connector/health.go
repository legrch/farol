package connector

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
		return RefusedAppNotReady
	}
	if saved.RuntimeGeneration != runtime {
		return RefusedAppChanged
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
		return RefusedAppChanged
	}
	switch TransportVerdict(sample.Seen, sample.Runtime, sample.Ready) {
	case TransportHealthy:
		if settings.Connector.Runtime.State != RuntimeReady || sample.Polled != sample.Runtime {
			return RefusedAppChanged
		}
		return nil
	case TransportExited:
		return RefusedExited
	case TransportUnknown:
		if ended {
			return RefusedUnknown
		}
	}
	return RefusedDoctor
}
