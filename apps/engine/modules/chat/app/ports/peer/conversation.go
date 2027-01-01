package peer

import "context"

// ConversationSettings reports the ChatGPT outcome. The channel closes when
// the observation is superseded, even if the setting changes back.
type ConversationSettings interface {
	Observe(context.Context) (unknown bool, changed <-chan struct{}, err error)
}

// TaskReady asks whether the saved ChatGPT setup allows a new task now.
type TaskReady func(context.Context) bool
