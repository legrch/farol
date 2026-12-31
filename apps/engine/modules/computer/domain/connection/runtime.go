package connection

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Connection pairs the saved settings with what this engine actually runs.
// A saved confirmation neither proves liveness nor permits a start.
type Connection struct {
	Saved   connector.Settings
	Process connector.Process
}

// Running requires this process to match the saved ready runtime.
func (c Connection) Running(build string) bool {
	return c.Process.Running && c.Saved.Running(build) && c.Saved.Connector.Runtime.RuntimeGeneration == c.Process.Runtime
}

// Start is the next step after discovery and any key change.
type Start uint8

const (
	Unresolved Start = iota
	CheckRunning
	StartNew
	Repair
)

// PlanStart never replaces a runtime whose outcome is unknown. A key change
// always needs its own start, even if a runtime is already present.
func (c Connection) PlanStart(build string, replacingKey bool) Start {
	runtime := c.Saved.Connector.Runtime
	switch {
	case c.Process.Unresolved || runtime != nil && runtime.State == connector.RuntimeUnknown:
		return Unresolved
	case !replacingKey && c.Running(build):
		return CheckRunning
	case runtime != nil:
		return Repair
	default:
		return StartNew
	}
}

// CanSample requires the session of the running connector and, after a start,
// the runtime named by that start.
func (c Connection) CanSample(build string, evidence *Evidence) bool {
	return c.Running(build) && c.Process.Session.Open &&
		(evidence == nil || evidence.RuntimeGeneration == c.Process.Runtime)
}

// Accepts checks a sample against the process read again after polling. A client
// that ended meanwhile answers for nothing, though its group is still owned.
// The caller checks the saved revision before asking for the process again.
func (c Connection) Accepts(current connector.Process, poll *Polling) bool {
	return c.Process == current && !current.Ended && poll != nil && poll.Binding == c.Process.Session.Binding
}

// Live reports a connector of this engine that runs, whose client died and whose
// session is still open, or that a recovery is giving back.
func Live(process connector.Process) bool {
	return process.Running || process.Session.Open || process.Recovering
}

// ClientEnded reports a saved runtime of unknown outcome whose tunnel client a
// confirmed halt has ended: no client runs, and the start owner holds no effect
// without a known end. A confirmed halt alone does not say the second.
func ClientEnded(current *document.Object, process connector.Process) bool {
	return current != nil && settings.Unsettled(current) && !process.Unresolved
}
