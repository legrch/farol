package peer

import "context"

// ConversationSettings reports the ChatGPT outcome. The channel closes when
// the observation is superseded, even if the setting changes back.
type ConversationSettings interface {
	Observe(context.Context) (*ObserveResult, error)
}

type ObserveResult struct {
	Unknown bool
	Changed <-chan struct{}
}

// TaskSetup answers whether the saved ChatGPT setup allows a new task now.
type TaskSetup interface {
	TaskReady(context.Context) bool
}
