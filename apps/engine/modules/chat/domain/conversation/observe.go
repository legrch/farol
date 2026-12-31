package conversation

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// The facts a page, a window and the context store report about a task.

// Activity is what a task's page shows.
type Activity string

const (
	ActivityIdle    Activity = "idle"
	ActivityRunning Activity = "running"
	ActivityUnknown Activity = "outcome_unknown"
)

// Observe records page activity. An idle page completes a running task and says
// nothing about any other: it never resolves an unknown outcome.
func (r Registry) Observe(id string, activity Activity) (Registry, error) {
	if activity != ActivityIdle && activity != ActivityRunning && activity != ActivityUnknown {
		return r, domain.ErrConversationValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		switch {
		case activity == ActivityRunning:
			return e.move(Running), nil
		case activity == ActivityUnknown:
			return e.move(Unknown), nil
		case e.task.Lifecycle == Running:
			return e.move(TabCompleted), nil
		}
		return 0, nil
	})
}

// Window records whether the task's window loaded. A failed load does not
// resolve an obligation or replace a completion already observed.
func (r Registry) Window(id string, opened bool) (Registry, error) {
	return r.change(id, func(e *entry) (uint64, error) {
		current := e.task.Lifecycle
		switch {
		case opened && current == Failed:
			return e.move(Idle), nil
		case !opened && current != Running && current != Unknown && current != TabCompleted:
			return e.move(Failed), nil
		}
		return 0, nil
	})
}

// SetContext replaces the context summary with the context store's, or clears
// it.
func (r Registry) SetContext(id string, context ContextSummary) (Registry, error) {
	if context.Presence == Omitted || !context.valid() {
		return r, domain.ErrConversationValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		if e.task.Context == context || (context.Presence == Cleared && e.task.Context.Presence == Omitted) {
			return 0, nil
		}
		e.task.Context = context
		return 1, nil
	})
}

// SetConversation records where the task's conversation is, empty for none. The
// URL is stored and not published, so it takes no revision step.
func (r Registry) SetConversation(id, url string) (Registry, error) {
	kept, ok := tabAddress(url)
	if !ok {
		return r, domain.ErrConversationValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		e.task.ConversationURL = kept
		return 0, nil
	})
}
