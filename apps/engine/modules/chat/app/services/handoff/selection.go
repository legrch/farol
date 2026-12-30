package handoff

import (
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// HistorySelection is what one backend start composes its history from.
type HistorySelection struct {
	// Retiring reports a start with a retirement owner, Fresh one with a new
	// session, and StoreMode how its stores opened.
	Retiring, Fresh bool
	StoreMode       domainhandoff.StoreMode
	// The compositions: the reader authority, one of the two readers, and the
	// retired archive.
	Authority, Empty, Recorded, Archive func() error
}

// ComposeHistory composes history only for a start that can have one: with a
// retirement owner or a fresh session. A first provisioning or a fresh session
// has no earlier session and reads the empty history; every other start reads
// what the retirement owner recorded. The authority precedes the reader and the
// reader precedes the archive, and the first failure ends it.
func ComposeHistory(cmd HistorySelection) error {
	if !cmd.Retiring && !cmd.Fresh {
		return nil
	}
	if err := cmd.Authority(); err != nil {
		return err
	}
	reader := cmd.Recorded
	if cmd.Fresh || cmd.StoreMode == domainhandoff.StoreCreate {
		reader = cmd.Empty
	}
	if err := reader(); err != nil {
		return err
	}
	return cmd.Archive()
}
