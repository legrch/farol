package access

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	kitclock "github.com/legrch/farol/pkg/clock"
)

// Clock is the native wall clock for trusted Computer composition. Fixed clocks
// are supplied only by disposable tests; the app depends on its consumer port.
type Clock = kitclock.System

func (s *Repo) now() (time.Time, error) {
	now := s.clock.Now()
	ms := now.UnixMilli()
	if ms <= 0 || ms > 9007199254740991 {
		return time.Time{}, fault.Unavailable()
	}
	return now, nil
}
