package settings

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The states of the settings file that no write may replace.
var (
	Corrupt        = errors.New("SETTINGS_CORRUPT")
	Unsafe         = errors.New("SETTINGS_UNSAFE")
	RenameRequired = errors.New("CONFIG_RENAME_REQUIRED")
	TooLarge       = errors.New("SETTINGS_TOO_LARGE")
	// WriteUnknown refuses every later write through a store whose conditional
	// publication may or may not have happened.
	WriteUnknown = errors.New("SETTINGS_WRITE_OUTCOME_UNKNOWN")
)

// Write says how one change is admitted into the document.
type Write struct {
	// Floor is the Task source withdrawal held in memory; zero holds none.
	Floor uint64
	// Fresh is a trusted host check, whose source evidence the floor does not
	// withdraw.
	Fresh bool
	// Proven is a settlement that proved the cause of a pending app check.
	Proven bool
	// Settling is the stop of an unknown runtime whose tunnel client is known to
	// have ended. It admits that exact stop and nothing else.
	Settling bool
	// Unstopped is a change that takes access away while no stop is confirmed: a
	// saved connector may still run.
	Unstopped bool
}

// Publication is the document that writing change over before would save: the
// change, every invalidation in its fixed order, and the revision that says
// something was saved. before is already floored.
//
// It refuses InputInvalid for a change that answers no document, and
// ConnectorUnknown for one that would erase a connector outcome still unknown.
func Publication(before *document.Object, change Change, write Write) (*document.Object, error) {
	answered, err := change(before)
	if err != nil {
		return nil, InputInvalid
	}
	transformed, err := document.Parse(answered)
	if err != nil {
		return nil, InputInvalid
	}
	candidate, moved := transformed, false
	// A step that has nothing to do answers the document it was given.
	step := func(next *document.Object, err error) bool {
		if err != nil {
			return false
		}
		moved, candidate = moved || next != candidate, next
		return true
	}
	ok := step(unbound(candidate), nil) &&
		step(carried(before, candidate, write.Unstopped)) &&
		step(stale(candidate)) &&
		step(agent(candidate), nil) &&
		step(source(candidate), nil) &&
		(write.Fresh || step(Floored(candidate, write.Floor), nil)) &&
		step(retained(before, candidate))
	if !ok {
		return nil, InputInvalid
	}
	if moved && candidate.Get("revision") == before.Get("revision") {
		candidate = candidate.With("revision", before.Count("revision")+1)
	}
	if candidate, err = document.Parse(candidate); err != nil {
		return nil, InputInvalid
	}
	if !(write.Settling && settles(before, candidate)) && erases(before, candidate, write.Proven) {
		return nil, ConnectorUnknown
	}
	return candidate, nil
}

// erases reports a write that would lose a connector outcome still unknown, as
// stale-runtime invalidation after a restart could.
func erases(before, candidate *document.Object, proven bool) bool {
	original := before.Get("connectors.secureMcp.runtime")
	runtime := candidate.Get("connectors.secureMcp.runtime")
	// A new file mark, and access taken away, move only the runtime's Computer
	// generation: the same uncertain write is still recorded.
	identity := func(value any) string {
		if held, _ := value.(*document.Object); held != nil && (marks(before, candidate) || narrows(before, candidate)) {
			value = held.With("computerGeneration", 0.0)
		}
		return string(document.Compact(value))
	}
	changed := identity(runtime) != identity(original)
	unknown := before.Flag("setup.connect.outcomeUnknown")
	cleared := unknown && !candidate.Flag("setup.connect.outcomeUnknown")
	if before.Text("connectors.secureMcp.runtime.state") == "outcome_unknown" && (changed || cleared) {
		return true
	}
	held := before.Flag("connectors.secureMcp.appVerificationPending") &&
		candidate.Flag("connectors.secureMcp.appVerificationPending")
	return unknown && (changed && !held || cleared && !proven)
}

// settles reports that candidate is a stop of the unknown runtime before held:
// its live records are gone, and the unknown flag is left to a pending app check
// alone, which the write neither raises nor settles.
func settles(before, candidate *document.Object) bool {
	const pending = "connectors.secureMcp.appVerificationPending"
	return Unsettled(before) &&
		candidate.Get("connectors.secureMcp.runtime") == nil &&
		candidate.Get("connectors.secureMcp.challenge") == nil &&
		candidate.Get("connectors.secureMcp.attachment") == nil &&
		candidate.Flag(pending) == before.Flag(pending) &&
		candidate.Flag("setup.connect.outcomeUnknown") == before.Flag(pending)
}

// Unsettled reports a saved runtime of unknown outcome.
func Unsettled(d *document.Object) bool {
	return d.Text("connectors.secureMcp.runtime.state") == "outcome_unknown"
}

// Uncertain reports a connector write or process of unknown outcome. A pending
// app check alone is not one.
func Uncertain(d *document.Object) bool {
	return d.Text("connectors.secureMcp.runtime.state") == "outcome_unknown" ||
		d.Flag("setup.connect.outcomeUnknown") && !d.Flag("connectors.secureMcp.appVerificationPending")
}

// Unfinished reports a Setup step or a folder edit of unknown outcome that says
// nothing of the connector itself.
func Unfinished(d *document.Object) bool {
	return d.Get("computer.pendingEdit") != nil ||
		d.Flag("setup.computer.outcomeUnknown") || d.Flag("setup.chatgpt.outcomeUnknown")
}

// DocumentPublication is what became of a conditional write.
type DocumentPublication uint8

const (
	DocumentCommitted DocumentPublication = iota + 1
	DocumentNotWritten
	DocumentUnknown
)

// The kinds of what a publication of the saved settings serves.
const (
	ServedNone    = "none"
	ServedEmpty   = "empty"
	ServedGranted = "granted"
)

// Served is what the publication of the saved settings serves: nothing, an
// explicit empty approval, or one that grants folders.
type Served struct {
	Kind        string
	Publication *wire.Publication
}
