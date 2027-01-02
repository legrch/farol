package clock

import (
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

func (Client) After(params clientport.AfterParams) clientport.Alarm {
	return time.AfterFunc(params.Delay, params.Run)
}
