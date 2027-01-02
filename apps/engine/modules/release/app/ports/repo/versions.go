// Package repo declares what the release module keeps on disk.
package repo

import "context"

// Versions are the versions of Farol that its profile keeps beside the
// installed one.
type Versions interface {
	// RemoveOld removes all of them without a copy. It is done where there are
	// none.
	RemoveOld(ctx context.Context) error
}
