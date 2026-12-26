package lease

// Liveness is what is known of a process that a lease names.
type Liveness uint8

// Only Ended lets anything be removed.
const (
	Unknown Liveness = iota
	Live
	Ended
)

// Seen is what the process table says of a process id now. StartedAt is nil when
// the start is not one instant.
type Seen struct {
	Known, Present bool
	StartedAt      *int64
}

// Every zone is a whole number of quarter hours from UTC, and no two of them are
// more than twenty-six hours apart.
const zoneStep, zoneSpan = 15 * 60_000, 26 * 3_600_000

// Liveness compares instants, never texts, which move with the time zone. A later
// start means that the process id was given again, but only sameZone: under
// another TZ the very same process can read as later. So it can when one of the
// two readers did not know the present zone of the machine, as the desktop after a
// journey: a difference that a zone could make says nothing.
func (c Child) Liveness(seen Seen, sameZone bool) Liveness {
	switch {
	case !seen.Known:
		return Unknown
	case !seen.Present:
		return Ended
	case c.StartedAt == nil || seen.StartedAt == nil:
		return Unknown
	case *seen.StartedAt == *c.StartedAt:
		return Live
	}
	later := *seen.StartedAt - *c.StartedAt
	if sameZone && later > 0 && (later%zoneStep != 0 || later > zoneSpan) {
		return Ended
	}
	return Unknown
}

// StartedAfter is whether a process that runs now began after a file was written,
// in whichever zone its start was read. A process that wrote the file did not.
func (s Seen) StartedAfter(written int64) bool {
	return s.Known && s.Present && s.StartedAt != nil && Before(written, *s.StartedAt)
}

// Before is whether a file was written before an instant for certain, though the two
// clocks may differ by as much as two zones do.
func Before(written, instant int64) bool { return instant-written > zoneSpan }

// Cause is why an extraction was kept, for the log.
type Cause string

// The causes. None says that the extraction may be removed.
const (
	None            Cause = ""
	Mismatched      Cause = "identity mismatch"
	LiveOwner       Cause = "live owner"
	LiveChild       Cause = "live child"
	UnknownLiveness Cause = "unknown liveness"
	Spawning        Cause = "spawning window"
	Unreadable      Cause = "lease unreadable"
	Untrusted       Cause = "lease untrusted"
	TooRecent       Cause = "legacy entry too recent"
	Shielded        Cause = "live owner in parent"
	NotInspected    Cause = "inspection failed"
	NotRemoved      Cause = "removal failed"
)

// Shields is whether an extraction kept for this cause may still have an owner at
// work, who may own one without a lease beside it too.
func (c Cause) Shields() bool {
	switch c {
	case Mismatched, NotInspected, Unreadable, Untrusted, LiveOwner, LiveChild, UnknownLiveness:
		return true
	}
	return false
}

// Judge is why the extraction must stay. observe looks a process up now.
//
// An announced lease may have a child that it does not name: its owner ended
// between the start and the record of it. No age proves that such a child ended,
// so the extraction stays.
func (l Lease) Judge(observe func(Child) Liveness) Cause {
	owner := observe(l.owner())
	if owner == Live {
		return LiveOwner
	}
	unknown := owner == Unknown
	live := false
	for _, child := range l.Children {
		switch observe(child) {
		case Live:
			live = true
		case Unknown:
			unknown = true
		}
	}
	switch {
	case live:
		return LiveChild
	case unknown:
		return UnknownLiveness
	case l.Step == Announced:
		return Spawning
	}
	return None
}

// legacyAge is how old an extraction without a lease has to be.
const legacyAge = 24 * 3_600_000

// JudgeLegacy is why an extraction without any lease must stay: older releases
// wrote none. shielded says that another one in the same folder may be in use.
func JudgeLegacy(modifiedAt, now int64, shielded bool) Cause {
	switch {
	case now-modifiedAt <= legacyAge:
		return TooRecent
	case shielded:
		return Shielded
	}
	return None
}
