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
	view := View{Epoch: s.Epoch, Phase: s.Phase}
	switch {
	case s.Operation != nil:
		view.Source = s.Operation.Source
	case s.LastCompletedRequest != nil:
		view.Source = s.LastCompletedRequest.Source
	}
	if (s.Phase == Blocked || s.Phase == OutcomeUnknown) && s.BlockedCode != nil {
		view.Code = *s.BlockedCode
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
	return View{Epoch: 1, Phase: Blocked, Code: code}
}
