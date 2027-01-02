package dispatch

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const (
	statusUnavailable = "unavailable"
	statusUnsupported = "unsupported"
	statusRefused     = "refused"
	statusUnknown     = "unknown"

	codeStopping = "COMPUTER_MCP_STOPPING"
	codeAborted  = "computer_mcp_aborted_after_dispatch"
	codeHandler  = "computer_mcp_handler_failed"
)

// The call in the context owns its session. The passage holds no live ports.
type passage struct{}

// Pass is the passage of the tools: it runs the work of the call that the context
// belongs to and classifies its outcome.
func (passage) Pass(ctx context.Context, work capabilityport.ToolWork) *document.Object {
	call, _ := ctx.Value(held{}).(*Call)
	if call == nil {
		return work.Fail(capabilityport.FailParams{
			Attempt: capabilityport.ToolAttempt{},
			Status:  statusRefused,
			Code:    codeHandler,
		})
	}
	return call.pass(work)
}

func (c *Call) pass(work capabilityport.ToolWork) *document.Object {
	s, effect := c.session, work.Effect()
	over, end := context.WithCancel(c.ctx)
	defer end()
	go func() {
		select {
		case <-s.serving.Done():
			end()
		case <-over.Done():
		}
	}()
	attempt := capabilityport.ToolAttempt{
		Resent: s.resent(effect),
		Over:   over.Done(),
	}
	var (
		answer          *document.Object
		marked          *mark
		dispatched, cut bool
	)
	_, stopping := s.closing()
	switch {
	case c.Cancelled():
		answer = work.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  statusRefused,
			Code:    capabilityport.CodeUnstarted,
		})
	case !c.entered || stopping:
		answer = work.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  statusRefused,
			Code:    codeStopping,
		})
	default:
		dispatched = true
		marked, attempt.Resent = s.mark(effect)
		answer, cut = c.work(work, attempt, effect.Changes)
		s.turn(c)
	}
	answer = c.judge(work, attempt, answer, effect, dispatched, cut)
	if effect.Effect && dispatched && answer.Text("status") == statusUnknown {
		s.doubt()
	}
	// Set before Finish, so that a panic there leaves the effect counted.
	c.effected = effect.Effect && dispatched
	answer = work.Finish(s.ctx, capabilityport.ToolFinishParams{
		Attempt: attempt,
		Answer:  answer,
	})
	switch answer.Text("status") {
	case statusRefused, statusUnavailable, statusUnsupported:
		// It had no effect that a later call could point at.
		c.effected = false
		s.unmark(effect, marked)
	}
	return answer
}

// judge is the last classification: what the client or a Stop overtook has no
// known outcome, whatever the engine still said. That holds for a request that
// was never written, too: it is too cautious and never wrong, and it is what the
// JavaScript server says.
func (c *Call) judge(work capabilityport.ToolWork, attempt capabilityport.ToolAttempt, answer *document.Object, effect capabilityport.ToolEffect, dispatched, cut bool) *document.Object {
	closing, stopping := c.session.closing()
	// The engine ends what a Stop overtakes and says so itself: that stands.
	refused := dispatched && answer.Text("status") == statusRefused && answer.Text("code") == codeStopping
	overtaken := statusRefused
	if dispatched {
		overtaken = statusUnknown
	}
	switch {
	case cut:
	case c.Cancelled() && dispatched:
		answer = work.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  overtaken,
			Code:    codeAborted,
		})
	case c.Cancelled():
		answer = work.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  overtaken,
			Code:    capabilityport.CodeUnstarted,
		})
	case stopping && !refused:
		answer = work.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  overtaken,
			Code:    codeStopping,
		})
	}
	// A closing process that got no outcome of a read has read nothing.
	if !effect.Changes && dispatched && closing && answer.Text("status") == statusUnknown {
		if _, held := answer.Member("data"); !held {
			answer = work.Fail(capabilityport.FailParams{
				Attempt: attempt,
				Status:  statusUnavailable,
				Code:    answer.Text("code"),
			})
		}
	}
	return answer
}

// work runs the work until it returns or the session answers what is overdue.
// The call then stays under way until the tool returns.
func (c *Call) work(work capabilityport.ToolWork, attempt capabilityport.ToolAttempt, changes bool) (answer *document.Object, cut bool) {
	done := make(chan *document.Object, 1)
	go func() { done <- c.guarded(work, attempt) }()
	select {
	case answer = <-done:
		return answer, false
	case <-c.session.late:
	}
	select {
	case answer = <-done:
		return answer, false
	default:
	}
	c.overdue = true
	go func() {
		<-done
		c.session.release(c)
	}()
	status := statusUnavailable
	if changes {
		status = statusUnknown
	}
	return work.Fail(capabilityport.FailParams{
		Attempt: attempt,
		Status:  status,
		Code:    codeStopping,
	}), true
}

// guarded runs the tool. A panic proves nothing about the outcome.
func (c *Call) guarded(work capabilityport.ToolWork, attempt capabilityport.ToolAttempt) (answer *document.Object) {
	defer func() {
		if recover() != nil {
			answer = work.Fail(capabilityport.FailParams{
				Attempt: attempt,
				Status:  statusUnknown,
				Code:    codeHandler,
			})
		}
	}()
	return work.Run(context.WithValue(c.session.ctx, held{}, c), attempt)
}
