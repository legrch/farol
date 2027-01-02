// Package clock gives the services of this module the time and its alarms.
package clock

import clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"

// Client is the process's clock. A time.Time it gave carries the monotonic
// reading, so a changed wall clock moves no lifetime.
type Client struct{}

var _ clientport.Clock = Client{}
