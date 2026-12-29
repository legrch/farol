package registry

type ReportKind uint8

const (
	PageActivity ReportKind = iota + 1
	Window
	Conversation
	Cancellation
)

type Report struct {
	Kind  ReportKind
	Value string
}

func (r Report) Apply(state Registry, task Ticket) (Registry, error) {
	live, ok := state.Task(task.TaskID)
	if !ok {
		return state, ErrMissing
	}
	if live.TurnID != task.TurnID {
		return state, ErrStale
	}
	switch r.Kind {
	case PageActivity:
		return state.Observe(task.TaskID, Activity(r.Value))
	case Window:
		if r.Value == "opened" || r.Value == "failed" {
			return state.Window(task.TaskID, r.Value == "opened")
		}
	case Conversation:
		return state.SetConversation(task.TaskID, r.Value)
	case Cancellation:
		return state.FinishCancel(task, CancelResult(r.Value))
	}
	return state, ErrValue
}

func (r Report) supersedes(old Report) bool {
	if old.Kind != r.Kind {
		return false
	}
	switch r.Kind {
	case Conversation:
		return true
	case Window:
		return r.Value == "failed" || r == old
	case PageActivity:
		return r.Value != "idle" || r == old
	}
	return false
}

// Only addresses cross a Cancel result. Idle and opened still need the
// preceding transition to distinguish completion and recovery from no change.
func (r Report) Append(list []Report) []Report {
	start := 0
	if r.Kind != Conversation {
		for i, item := range list {
			if item.Kind == Cancellation {
				start = i + 1
			}
		}
	}
	next := make([]Report, 0, len(list)+1)
	for i, item := range list {
		if i < start || !r.supersedes(item) {
			next = append(next, item)
		}
	}
	return append(next, r)
}

// A page survives its registry, but a Cancel ticket and an old window
// failure do not. Idle needs the activity that ended on that page.
type Page struct {
	ID, TurnID       string
	Conversation     *string
	Activity, Before Activity
}

func (p Page) Valid() bool {
	if p.Conversation != nil {
		if _, ok := address(*p.Conversation); !ok {
			return false
		}
	}
	if p.Before != "" && (p.Activity != ActivityIdle || p.Before != ActivityRunning && p.Before != ActivityUnknown) {
		return false
	}
	return p.Activity == "" || p.Activity == ActivityIdle || p.Activity == ActivityRunning || p.Activity == ActivityUnknown
}

func (p Page) Reports(state Registry) []Report {
	live, ok := state.Task(p.ID)
	if !ok || live.TurnID != p.TurnID {
		return nil
	}
	var facts []Report
	if p.Conversation != nil {
		facts = append(facts, Report{Conversation, *p.Conversation})
	}
	if live.Lifecycle == Unknown || p.Activity == "" {
		return facts
	}
	if p.Before == ActivityUnknown || p.Before == ActivityRunning && live.Lifecycle != Completed {
		facts = append(facts, Report{PageActivity, string(p.Before)})
	}
	return append(facts, Report{PageActivity, string(p.Activity)})
}
