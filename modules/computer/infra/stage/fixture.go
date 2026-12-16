package stage

// Fixture is a test seam for the boot tests that need an Owner without a
// qualified profile. Production code never constructs it. Its Owner retains
// no profile and lends nothing: every Run is refused, and Close joins Active.
type Fixture struct {
	// Active, when set, is the attempt Close joins until it is closed.
	Active chan struct{}
}

// Owner returns an Owner that retains no profile.
func (f Fixture) Owner() *Owner { return &Owner{active: f.Active} }

// FixtureClosing reports whether Close has begun, for the boot tests that
// must observe a Close that is joined on a running attempt.
func FixtureClosing(o *Owner) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.closed
}
