// Package clock gives the owner of the Route B turns the time and its alarms.
package clock

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// System is the process's clock. A time.Time it gave carries the monotonic
// reading, so a changed wall clock moves no lifetime.
type System struct{}

var _ client.Clock = System{}

func (System) Now() time.Time { return time.Now() }

func (System) After(d time.Duration, run func()) client.Alarm { return time.AfterFunc(d, run) }
