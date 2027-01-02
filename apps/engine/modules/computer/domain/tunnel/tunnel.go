// Package tunnel holds what is known of the one tunnel-client process: the file
// it runs from, what is observed of it and what it reports.
package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The codes that refuse what is asked of the tunnel's owner.
const (
	CodeWithdrawn = "CONNECTOR_ADMISSION_WITHDRAWN"
	CodeUnusable  = "CONNECTOR_RUNTIME_OPTIONS_INVALID"
	CodeUnjudged  = "SETTINGS_UNAVAILABLE"
)

// Host is where the desktop keeps the connector: its private root and what the
// client is given as HOME and TMPDIR.
type Host struct {
	Root string
	Home string
	Temp string
}

// Executable is the selected tunnel-client file and the digest it was
// selected by.
type Executable struct {
	Path   string
	SHA256 string
}

// Health is one passive health read of the running tunnel. A nil
// Snapshot is a read that gave nothing; ExpectedInstanceID is the instance the
// first read of this tunnel named. It is never authority.
type Health struct {
	RuntimeGeneration  string
	ExpectedInstanceID string
	Snapshot           *connection.Sample
}

// Exit is what was observed about the end of the tunnel-client itself.
// The zero value says that its end is unknown. An exited client has a Code or
// a Signal name. It is not a statement about the rest of its process group.
type Exit struct {
	Exited bool
	Code   *int
	Signal string
}

// State is a detached observation. Running covers an owned tunnel that
// no Stop has settled and a start whose outcome is unknown; Unresolved says
// that an unknown effect now forbids Configure, Start and Stop.
type State struct {
	Running           bool
	Unresolved        bool
	RuntimeGeneration string
	Exit              *Exit
}

// Selection names a file the owner picked. Expected, when set, is the
// discovery the pick came from, which the file must still match.
type Selection struct {
	Path     string
	Expected *Executable
}

// Probed is a client that has the command surface the connector uses.
type Probed struct {
	Executable Executable
	Version    string
}

// Polling is one read of the running tunnel's own poll counters. A nil
// number was not reported. It is never authority.
type Polling struct {
	RuntimeGeneration string
	Cycles            *uint64
	Errors            *uint64
	LastSuccessMillis *uint64
}

// The phases, sources and events of a tunnel's lifecycle reports.
const (
	Startup = "startup"
	Active  = "active"
	Closing = "closing"

	ClientSource = "connector-tunnel"
	AnchorSource = "connector-anchor"
)

// Report is one content-free diagnostic of one tunnel's lifetime. Each
// source and event is reported once per tunnel. It changes nothing.
type Report struct {
	Source            string
	Event             string
	Code              string
	Unknown           bool
	Phase             string
	RuntimeGeneration string
	ExitCode          *int
	Signal            string
	Forced            bool
}

// Snapshot is one state of the tunnel. Of two the higher Revision is the later
// one, and Stops counts the Stops received before it.
type Snapshot struct {
	State
	Stops    uint64
	Revision uint64
}

// Check is one judged health check. Refused is the code of one that is not
// healthy: with Evidence it is what the sample found, without it nothing is said
// about the runtime. The rest is set only of a healthy one.
type Check struct {
	Refused  string
	Evidence bool
	State    Snapshot
	Ready    bool
	Verdict  connector.Verdict
	Polling  *Polling
}
