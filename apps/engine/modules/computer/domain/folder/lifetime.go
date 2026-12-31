package folder

import "time"

// How long a picked folder and a previewed edit may still be used.
const (
	PickLifetime    = 5 * time.Minute
	PreviewLifetime = 10 * time.Minute
)

// How long one command waits for the folders it reads, and the launch check for
// all of them: under the desktop's wait for the answer of a command that writes,
// with time left for the write.
const ReadLimit = 20 * time.Second

// How long a record write may take once its request no longer bounds it.
const RecordLimit = 10 * time.Second

// Expired reports that until has passed at the moment at, on the monotonic
// clock or on the wall clock. The monotonic one stands still while the machine
// sleeps, and the wall one can be set back, so neither alone ends a thing.
func Expired(until, at time.Time) bool {
	return passed(until.Sub(at), until.Round(0).Sub(at.Round(0)))
}

func passed(monotonic, wall time.Duration) bool {
	return monotonic <= 0 || wall <= 0
}
