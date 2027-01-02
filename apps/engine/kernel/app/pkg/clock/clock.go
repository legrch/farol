// Package clock is the passive clock that the application layers of the modules
// share.
package clock

import "time"

// Clock tells the time of day.
type Clock interface {
	Now() time.Time
}
