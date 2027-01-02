package task

import (
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Verdict is what the held task is worth now.
type Verdict struct {
	// Code says why it may not be sent; empty, it may.
	Code string
	// Drop: with that code it never will be, so the preview is given up.
	Drop bool
	// Stands: a new preparation shows this preview again instead of a new one.
	Stands bool
	// Confirmable: the account may be asked about. It was verified by this build.
	Confirmable bool
}

// Refused is the verdict that keeps or drops a preview for a failure.
func Refused(why *failure.Error, drop bool) Verdict {
	return Verdict{
		Code: why.Code(),
		Drop: drop,
	}
}

// Current compares the facts with what was held when the preview was made. The
// copies of an attachment task are judged apart, where they are read.
func (t Task) Current(facts Facts, at time.Time) Verdict {
	readonly := t.kind == operation.Readonly
	if t.Expired(at) {
		if readonly {
			return Refused(domain.ErrReadExpired, true)
		}
		return Refused(domain.ErrAttachmentExpired, true)
	}
	settings := facts.Settings
	if settings == nil {
		return Refused(domain.ErrSettings, false)
	}
	account := settings.Account == t.origin.Account
	stands := account && (!readonly || settings.Generation == t.origin.Generation)
	verdict := Verdict{
		Stands:      stands,
		Confirmable: settings.AccountBuild == facts.Build,
	}
	switch {
	case settings.ReviewRequired:
		// The copies of an attachment task wait for the review with it.
		verdict.Code, verdict.Drop = domain.ErrTaskReview.Code(), readonly
	case !account:
		verdict.Code, verdict.Drop = domain.ErrAccountUnverified.Code(), true
	case readonly && (settings.Generation != t.origin.Generation || !settings.verified(t.origin.Workspace)):
		verdict.Code, verdict.Drop = domain.ErrWorkspaceUnidentified.Code(), true
	}
	if verdict.Code != "" {
		verdict.Confirmable = false
	}
	return verdict
}
