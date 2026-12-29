package peer

import "context"

// ConversationSettings reports the ChatGPT outcome. The channel closes when
// the observation is superseded, even if the setting changes back.
type ConversationSettings interface {
	Observe(context.Context) (unknown bool, changed <-chan struct{}, err error)
}
