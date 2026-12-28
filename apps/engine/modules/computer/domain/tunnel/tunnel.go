// Package tunnel holds what is known of the one tunnel-client process: the file
// it runs from, what is observed of it and what it reports.
package tunnel

import "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"

// Executable is the selected tunnel-client file and the digest it was
// selected by.
type Executable struct{ Path, SHA256 string }

// Health is one passive health read of the running tunnel. A nil
// Snapshot is a read that gave nothing; ExpectedInstanceID is the instance the
// first read of this tunnel named. It is never authority.
type Health struct {
	RuntimeGeneration, ExpectedInstanceID string
	Snapshot                              *connection.Sample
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
	Running, Unresolved bool
	RuntimeGeneration   string
	Exit                *Exit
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
	RuntimeGeneration                 string
	Cycles, Errors, LastSuccessMillis *uint64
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
	Source, Event, Code string
	Unknown             bool
	Phase               string
	RuntimeGeneration   string
	ExitCode            *int
	Signal              string
	Forced              bool
}
