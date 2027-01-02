package clock

import (
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

func (Client) After(d time.Duration, run func()) clientport.Alarm {
	return time.AfterFunc(d, run)
}
