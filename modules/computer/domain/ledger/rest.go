package ledger

// Rests reports that a record may leave memory: it is settled and the journal
// answers every later question about it. An edit or a scratch attempt stays,
// as does a process that is busy, uncertain, or still holds a result the
// journal has not acknowledged or its output in memory.
func Rests(e Entry) bool {
	if e.Missing || e.Phase != Settled || e.Scratch || e.Edit != nil {
		return false
	}
	p := e.Process
	switch {
	case p == nil:
		return true
	case p.Unknown || p.Busy:
		return false
	case !p.Result && !p.Service:
		return true
	default:
		return p.Published && p.Released
	}
}
