// Package clock gives the services of this module the time and its alarms.
package clock

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// Client is the process's clock. A time.Time it gave carries the monotonic
// reading, so a changed wall clock moves no lifetime.
type Client struct{}

var _ client.Clock = Client{}

func (Client) Now() time.Time {
	return time.Now()
}

func (Client) After(d time.Duration, run func()) client.Alarm {
	return time.AfterFunc(d, run)
}
