package dispatch

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Run does the call and gives the result of tools/call as JSON, or one of the
// errors of the tools' port. A panic of the tools outside Run of their work is
// a problem in the result, which does not say what became of an effect.
func (c *Call) Run() (result []byte, err error) {
	defer func() {
		if recover() != nil {
			c.Undelivered()
			result, err = []byte(problem), nil
		}
		if !c.overdue {
			c.session.release(c)
		}
	}()
	return c.session.tools.Call(c.ctx, c.name, c.arguments)
}

const (
	statusUnavailable = "unavailable"
	statusUnsupported = "unsupported"
	statusRefused     = "refused"
	statusUnknown     = "unknown"

	codeStopping = "COMPUTER_MCP_STOPPING"
	codeAborted  = "computer_mcp_aborted_after_dispatch"
	codeHandler  = "computer_mcp_handler_failed"
)

// problem is the result of a call whose tool failed outside its work.
const problem = `{"content":[{"type":"text","text":"` + codeHandler + `"}],"isError":true}`

// remembered bounds the effects a session remembers. An evicted one is taken
// for new, as after a reconnect.
const remembered = 1024

// mark counts the calls of one effect that are under way or ended without a
// refusal.
type mark struct{ calls int }

// Call is one call of a session. Cancel may come at any time; Run comes once.
type Call struct {
	session   *Session
	name      string
	arguments []byte
	entered   bool
	// number is its place among the calls of the session.
	number uint64
	// overdue says that the work goes on behind an answer that did not wait.
	overdue bool
	// effected says that the call was sent as an effect that may have happened.
	effected bool

	// before is closed when the call that was entered before this one and every
	// earlier one have their place at the engine or need none, placed when this
	// one has too: the engine gets the calls in the client's order.
	before <-chan struct{}
	placed chan struct{}
	// told takes one value: only its sender closes placed.
	told chan struct{}

	ctx    context.Context
	cancel context.CancelFunc
}

// place lets the calls behind this one go on.
func (c *Call) place() {
	select {
	case c.told <- struct{}{}:
		close(c.placed)
	default:
	}
}

// forgo ends the wait for a call that sends nothing more. One that never sent
// anything does not let the next one overtake those before it.
func (c *Call) forgo() {
	select {
	case <-c.before:
		c.place()
	default:
		go func() {
			<-c.before
			c.place()
		}()
	}
}

// held is the key under which the context of a call carries it to the gate.
type held struct{}

// Enter takes one call of a listed tool. From here on a session that closes
// waits for its Run.
func (s *Session) Enter(name string, arguments []byte) *Call {
	call := &Call{session: s, name: name, arguments: arguments, placed: make(chan struct{}), told: make(chan struct{}, 1)}
	call.ctx, call.cancel = context.WithCancel(context.WithValue(s.ctx, held{}, call))
	call.entered = s.enter(call)
	return call
}

// Cancel withdraws the call. One that has not started is refused; one that has
// is unknown, and the engine is not told: it finishes what it does. The owner
// also cancels each call that it has answered, which lets the one whose
// outcome came next be answered.
func (c *Call) Cancel() { c.cancel() }

// Undelivered is told of a call that has run and whose answer the client did
// not get: nobody then knows the outcome of an effect that may have happened.
func (c *Call) Undelivered() {
	if c.effected {
		c.session.doubt()
	}
}

// Cancelled reports whether nobody waits for the answer.
func (c *Call) Cancelled() bool { return c.ctx.Err() != nil }

// The call in the context owns its session. The gate holds no live ports.
type gate struct{}

// Pass is the gate of the tools: it runs the work of the call that the context
// belongs to and classifies its outcome.
func (gate) Pass(ctx context.Context, work capability.ToolWork) *document.Object {
	call, _ := ctx.Value(held{}).(*Call)
	if call == nil {
		return work.Fail(capability.ToolAttempt{}, statusRefused, codeHandler)
	}
	return call.pass(work)
}

func (c *Call) pass(work capability.ToolWork) *document.Object {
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
	attempt := capability.ToolAttempt{Resent: s.resent(effect), Over: over.Done()}
	var (
		answer          *document.Object
		marked          *mark
		dispatched, cut bool
	)
	_, stopping := s.closing()
	switch {
	case c.Cancelled():
		answer = work.Fail(attempt, statusRefused, capability.CodeUnstarted)
	case !c.entered || stopping:
		answer = work.Fail(attempt, statusRefused, codeStopping)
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
	answer = work.Finish(s.ctx, attempt, answer)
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
func (c *Call) judge(work capability.ToolWork, attempt capability.ToolAttempt, answer *document.Object, effect capability.ToolEffect, dispatched, cut bool) *document.Object {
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
		answer = work.Fail(attempt, overtaken, codeAborted)
	case c.Cancelled():
		answer = work.Fail(attempt, overtaken, capability.CodeUnstarted)
	case stopping && !refused:
		answer = work.Fail(attempt, overtaken, codeStopping)
	}
	// A closing process that got no outcome of a read has read nothing.
	if !effect.Changes && dispatched && closing && answer.Text("status") == statusUnknown {
		if _, held := answer.Member("data"); !held {
			answer = work.Fail(attempt, statusUnavailable, answer.Text("code"))
		}
	}
	return answer
}

// work runs the work until it returns or the session answers what is overdue.
// The call then stays under way until the tool returns.
func (c *Call) work(work capability.ToolWork, attempt capability.ToolAttempt, changes bool) (answer *document.Object, cut bool) {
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
	return work.Fail(attempt, status, codeStopping), true
}

// guarded runs the tool. A panic proves nothing about the outcome.
func (c *Call) guarded(work capability.ToolWork, attempt capability.ToolAttempt) (answer *document.Object) {
	defer func() {
		if recover() != nil {
			answer = work.Fail(attempt, statusUnknown, codeHandler)
		}
	}()
	return work.Run(context.WithValue(c.session.ctx, held{}, c), attempt)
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
