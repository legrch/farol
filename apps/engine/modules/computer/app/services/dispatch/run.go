package dispatch

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

const (
	statusUnavailable = "unavailable"
	statusUnsupported = "unsupported"
	statusRefused     = "refused"
	statusUnknown     = "unknown"

	codeStopping      = "COMPUTER_MCP_STOPPING"
	codeAbortedBefore = "computer_mcp_aborted_before_dispatch"
	codeAbortedAfter  = "computer_mcp_aborted_after_dispatch"
	codeHandler       = "computer_mcp_handler_failed"
)

// remembered bounds the effects a session remembers. An evicted one is taken
// for new, as after a reconnect.
const remembered = 1024

// mark counts the calls of one effect that are under way or ended without a
// refusal.
type mark struct{ calls int }

// Call is one call of a session. Cancel may come at any time; Run comes once.
type Call struct {
	session   *Session
	id, name  string
	arguments []byte
	entered   bool
	// overdue says that the work goes on behind an answer that did not wait.
	overdue bool

	ctx    context.Context
	cancel context.CancelFunc
}

// held is the key under which the context of a call carries it to the gate.
type held struct{}

// Enter takes one call of a listed tool. From here on a session that closes
// waits for its Run.
func (s *Session) Enter(id, name string, arguments []byte) *Call {
	call := &Call{session: s, id: id, name: name, arguments: arguments}
	call.ctx, call.cancel = context.WithCancel(context.WithValue(s.ctx, held{}, call))
	call.entered = s.enter(call)
	return call
}

// Cancel withdraws the call. One that has not started is refused; one that has
// is unknown, and the engine is not told: it finishes what it does.
func (c *Call) Cancel() { c.cancel() }

// Cancelled reports whether nobody waits for the answer.
func (c *Call) Cancelled() bool { return c.ctx.Err() != nil }

// Run does the call. A panic of the tools outside Run of their work is a problem
// of the answer; an effect that it followed is already counted.
func (c *Call) Run() (result capability.ToolResult) {
	defer func() {
		if recover() != nil {
			result = capability.ToolResult{Problem: codeHandler}
		}
		if !c.overdue {
			c.session.release(c)
		}
	}()
	return c.session.tools.Call(c.ctx, c.name, c.arguments)
}

// Pass is the gate of the tools: it runs the work of the call that the context
// belongs to and classifies its outcome.
func (s *Session) Pass(ctx context.Context, work capability.ToolWork) capability.ToolAnswer {
	call, _ := ctx.Value(held{}).(*Call)
	if call == nil {
		return work.Fail(capability.ToolAttempt{}, statusRefused, codeHandler)
	}
	return call.pass(work)
}

func (c *Call) pass(work capability.ToolWork) capability.ToolAnswer {
	s, effect := c.session, work.Effect()
	over, end := context.WithCancel(c.ctx)
	defer end()
	defer context.AfterFunc(s.serving, end)()
	attempt := capability.ToolAttempt{RequestID: c.id, Resent: s.resent(effect), Over: over.Done()}
	var (
		answer          capability.ToolAnswer
		marked          *mark
		dispatched, cut bool
	)
	_, stopping := s.closing()
	switch {
	case c.Cancelled():
		answer = work.Fail(attempt, statusRefused, codeAbortedBefore)
	case !c.entered || stopping:
		answer = work.Fail(attempt, statusRefused, codeStopping)
	default:
		dispatched = true
		marked, attempt.Resent = s.mark(effect)
		answer, cut = c.work(work, attempt, effect.Changes)
	}
	answer = c.judge(work, attempt, answer, effect, dispatched, cut)
	if effect.Effect && dispatched && answer.Status == statusUnknown {
		s.doubt()
	}
	answer = work.Finish(s.ctx, attempt, answer)
	switch answer.Status {
	case statusRefused, statusUnavailable, statusUnsupported:
		// It had no effect that a later call could point at.
		s.unmark(effect, marked)
	}
	return answer
}

// judge is the last classification: what the client or a Stop overtook has no
// known outcome, whatever the engine still said.
func (c *Call) judge(work capability.ToolWork, attempt capability.ToolAttempt, answer capability.ToolAnswer, effect capability.ToolEffect, dispatched, cut bool) capability.ToolAnswer {
	closing, stopping := c.session.closing()
	// The engine ends what a Stop overtakes and says so itself: that stands.
	refused := dispatched && answer.Status == statusRefused && answer.Code == codeStopping
	overtaken := statusRefused
	if dispatched {
		overtaken = statusUnknown
	}
	switch {
	case cut:
	case c.Cancelled() && dispatched:
		answer = work.Fail(attempt, overtaken, codeAbortedAfter)
	case c.Cancelled():
		answer = work.Fail(attempt, overtaken, codeAbortedBefore)
	case stopping && !refused:
		answer = work.Fail(attempt, overtaken, codeStopping)
	}
	// A closing process that got no outcome of a read has read nothing.
	if !effect.Changes && dispatched && closing && answer.Status == statusUnknown && !answer.HasData {
		answer = work.Fail(attempt, statusUnavailable, answer.Code)
	}
	return answer
}

// work runs the work until it returns or the session answers what is overdue.
// The call then stays under way until the tool returns.
func (c *Call) work(work capability.ToolWork, attempt capability.ToolAttempt, changes bool) (answer capability.ToolAnswer, cut bool) {
	done := make(chan capability.ToolAnswer, 1)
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
	return work.Fail(attempt, status, codeStopping), true
}

// guarded runs the tool. An error or a panic that nobody classified proves
// nothing about the outcome.
func (c *Call) guarded(work capability.ToolWork, attempt capability.ToolAttempt) (answer capability.ToolAnswer) {
	defer func() {
		if recover() != nil {
			answer = work.Fail(attempt, statusUnknown, codeHandler)
		}
	}()
	answer, err := work.Run(c.session.ctx, attempt)
	if err == nil {
		return answer
	}
	var classified *failure.Error
	if !errors.As(err, &classified) || classified.Code() == "" {
		return work.Fail(attempt, statusUnknown, codeHandler)
	}
	status := statusUnknown
	switch failure.Of(err) {
	case failure.Refused:
		status = statusRefused
	case failure.Unavailable:
		status = statusUnavailable
	}
	return work.Fail(attempt, status, classified.Code())
}

// named is the key of an effect, empty for a call that names none.
func named(effect capability.ToolEffect) string {
	if !effect.Effect || effect.OperationID == "" {
		return ""
	}
	return effect.Family + " " + effect.OperationID
}

func (s *Session) resent(effect capability.ToolEffect) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent[named(effect)] != nil
}

// mark remembers an effect that is about to be sent, and says whether it was.
func (s *Session) mark(effect capability.ToolEffect) (*mark, bool) {
	name := named(effect)
	if name == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	marked, resent := s.sent[name]
	if !resent {
		if len(s.order) >= remembered {
			delete(s.sent, s.order[0])
			s.order = s.order[1:]
		}
		marked = &mark{}
		s.sent[name] = marked
		s.order = append(s.order, name)
	}
	marked.calls++
	return marked, resent
}

// unmark takes back one call's own mark: another call of the same effect may
// have had it.
func (s *Session) unmark(effect capability.ToolEffect, marked *mark) {
	if marked == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	marked.calls--
	name := named(effect)
	if marked.calls == 0 && s.sent[name] == marked {
		delete(s.sent, name)
		s.order = slices.DeleteFunc(s.order, func(other string) bool { return other == name })
	}
}
