package registry

// The facts a page, a window, the record of an earlier version's Agent and the
// context store report about a task.

// Activity is what a task's page shows.
type Activity string

const (
	ActivityIdle    Activity = "idle"
	ActivityRunning Activity = "running"
	ActivityUnknown Activity = "outcome_unknown"
)

// Observe records page activity. An idle page completes a running task and says
// nothing about any other: it never resolves an unknown outcome. It says nothing
// either while a turn Farol admitted is open: the turn's own end says how it
// ended.
func (r Registry) Observe(id string, activity Activity) (Registry, error) {
	if activity != ActivityIdle && activity != ActivityRunning && activity != ActivityUnknown {
		return r, ErrValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		switch {
		case activity == ActivityRunning:
			return e.move(Running), nil
		case activity == ActivityUnknown:
			return e.move(Unknown), nil
		case e.turn.opened && !e.turn.settled && !e.turn.cancelled:
			return 0, nil
		case e.task.Lifecycle == Running:
			return e.move(Completed), nil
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
		case !opened && current != Running && current != Unknown && current != Completed:
			return e.move(Failed), nil
		}
		return 0, nil
	})
}

// SetAgent replaces the summary of the Agent an earlier version gave the task, or
// clears it. Nothing starts one.
func (r Registry) SetAgent(id string, agent AgentSummary) (Registry, error) {
	if agent.Presence == Omitted || !agent.valid() {
		return r, ErrValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		// Clearing what was never written changes nothing and writes no null.
		if e.task.Agent == agent || (agent.Presence == Cleared && e.task.Agent.Presence == Omitted) {
			return 0, nil
		}
		e.task.Agent = agent
		return 1, nil
	})
}

// SetContext replaces the context summary with the context store's, or clears
// it.
func (r Registry) SetContext(id string, context ContextSummary) (Registry, error) {
	if context.Presence == Omitted || !context.valid() {
		return r, ErrValue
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
	kept, ok := address(url)
	if !ok {
		return r, ErrValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		e.task.ConversationURL = kept
		return 0, nil
	})
}
