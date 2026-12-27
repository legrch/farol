package updater

const taskGrantLifetimeMS int64 = 12 * 60 * 60 * 1000

// TaskGrant describes the saved route and the time at which it is assessed.
// A nil expiry means that no route exists.
type TaskGrant struct {
	NowMS     int64
	ExpiresMS *int64
}

func (g TaskGrant) valid() bool {
	return g.NowMS >= 0 && (g.ExpiresMS == nil || *g.ExpiresMS >= 0)
}

// Expired reports whether an explicit route ended at least twelve hours ago.
// This conclusion does not depend on being able to read the old journal.
func (g TaskGrant) Expired() bool {
	return g.valid() && g.ExpiresMS != nil && g.NowMS >= *g.ExpiresMS &&
		g.NowMS-*g.ExpiresMS >= taskGrantLifetimeMS
}

// Clear reports whether a successful journal scan leaves no task grant to drain.
// newestNanos is the newest task record's Unix timestamp in nanoseconds.
func (g TaskGrant) Clear(count int, newestNanos int64) bool {
	if !g.valid() || count < 0 {
		return false
	}
	if count == 0 || g.Expired() {
		return true
	}
	if g.ExpiresMS != nil && *g.ExpiresMS > g.NowMS {
		return false
	}
	// A valid pre-epoch mtime can represent an old task. Division rounds
	// toward zero, so at an equal quotient a negative remainder is older.
	cutoffMS := g.NowMS - taskGrantLifetimeMS
	newestMS := newestNanos / 1_000_000
	return newestMS < cutoffMS || (newestMS == cutoffMS && newestNanos%1_000_000 <= 0)
}
