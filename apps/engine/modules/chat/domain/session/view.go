package session

import "regexp"

// View is what a task shows of its context. An empty Source is none.
type View struct {
	Epoch  int64
	Phase  Phase
	Source Source
	Code   string
}

// View is the view of a session.
func (s Session) View() View {
	view := View{
		Epoch: s.epoch,
		Phase: s.phase,
	}
	switch {
	case s.operation != nil:
		view.Source = s.operation.Source
	case s.lastCompletedRequest != nil:
		view.Source = s.lastCompletedRequest.Source
	}
	if (s.phase == Blocked || s.phase == OutcomeUnknown) && s.blockedCode != nil {
		view.Code = *s.blockedCode
	}
	return view
}

// StateUnreadable says that what is stored of a context could not be read.
const StateUnreadable = "CONTEXT_STATE_UNREADABLE"

var contextCode = regexp.MustCompile(`^CONTEXT_[A-Z_]+$`)

// Unreadable is the view of a context that cannot be read, shown as blocked. A
// code that is none of the context's is not shown.
func Unreadable(code string) View {
	if !contextCode.MatchString(code) {
		code = StateUnreadable
	}
	return View{
		Epoch: 1,
		Phase: Blocked,
		Code:  code,
	}
}
