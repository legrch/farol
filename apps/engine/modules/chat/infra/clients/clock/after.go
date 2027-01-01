package clock

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

func (Client) After(d time.Duration, run func()) client.Alarm {
	return time.AfterFunc(d, run)
}
