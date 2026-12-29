package session

import (
	"context"
	"regexp"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const stateUnreadable = "CONTEXT_STATE_UNREADABLE"

// View is what a task shows of its context. An empty Source is none.
type View struct {
	Epoch  int64
	Phase  session.Phase
	Source session.Source
	Code   string
}

// ViewOf is the view of a session.
func ViewOf(s session.Session) View {
	view := View{Epoch: s.Epoch, Phase: s.Phase}
	switch {
	case s.Operation != nil:
		view.Source = s.Operation.Source
	case s.LastCompletedRequest != nil:
		view.Source = s.LastCompletedRequest.Source
	}
	if (s.Phase == session.Blocked || s.Phase == session.OutcomeUnknown) && s.BlockedCode != nil {
		view.Code = *s.BlockedCode
	}
	return view
}

var contextCode = regexp.MustCompile(`^CONTEXT_[A-Z_]+$`)

// Shown reads what one task shows. A store that cannot be read is shown as
// blocked, never as nothing; a task without a stored session shows none.
func Shown(ctx context.Context, store repo.ContextStore, binding session.Binding) (View, bool) {
	current, found, err := store.Load(ctx, binding)
	if err != nil {
		code := err.Error()
		if !contextCode.MatchString(code) {
			code = stateUnreadable
		}
		return View{Epoch: 1, Phase: session.Blocked, Code: code}, true
	}
	if !found {
		return View{}, false
	}
	return ViewOf(current), true
}
