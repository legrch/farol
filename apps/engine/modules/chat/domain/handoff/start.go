package handoff

// SelectJournal selects the one way a start opens its journal. A start that
// names a host lifetime and claimed no session takes part in the handoff. A
// fresh session, and a legacy or test launch without an exact host lifetime,
// create only the strict journal and receive no retirement or successor
// capability. A failure is never answered by the other way.
func SelectJournal(fresh bool, hostLifetimeID string, strict, throughHandoff func() error) error {
	if !fresh && hostLifetimeID != "" {
		return throughHandoff()
	}
	return strict()
}

// Start selects how the journal of one backend opens over the handoff record.
// Binding is that backend's own, and the drain witness is the trusted host's.
type Start struct {
	Mode                       StoreMode
	Binding                    Binding
	PreviousHostDrainConfirmed bool
}

// HistorySelection is what one backend start composes its history from.
type HistorySelection struct {
	// Retiring reports a start with a retirement owner, Fresh one with a new
	// session, and StoreMode how its stores opened.
	Retiring  bool
	Fresh     bool
	StoreMode StoreMode
	// The compositions: the reader authority, one of the two readers, and the
	// retired archive.
	Authority func() error
	Empty     func() error
	Recorded  func() error
	Archive   func() error
}

// SelectHistory composes history only for a start that can have one: with a
// retirement owner or a fresh session. A first provisioning or a fresh session
// has no earlier session and reads the empty history; every other start reads
// what the retirement owner recorded. The authority precedes the reader and the
// reader precedes the archive, and the first failure ends it.
func SelectHistory(cmd HistorySelection) error {
	if !cmd.Retiring && !cmd.Fresh {
		return nil
	}
	if err := cmd.Authority(); err != nil {
		return err
	}
	reader := cmd.Recorded
	if cmd.Fresh || cmd.StoreMode == StoreCreate {
		reader = cmd.Empty
	}
	if err := reader(); err != nil {
		return err
	}
	return cmd.Archive()
}
