package dispatch

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/fake"
)

// member is a scripted connection. Observe ends with the first value of
// observed, Leave answers with the leaves in turn and then with nil.
type member struct {
	observed chan error // nil is a Stop
	done     chan struct{}
	// asked, where set, holds back the question about a Stop.
	asked    chan struct{}
	requests chan request
	once     sync.Once

	mu     sync.Mutex
	leaves []error
	left   []bool
	closed int
	joined string
	join   error
}

func (m *member) Join(_ context.Context, digest string) error {
	m.joined = digest
	return m.join
}

func (m *member) Observe(ctx context.Context, asked func()) (bool, error) {
	if m.asked != nil {
		<-m.asked
	}
	asked()
	select {
	case err := <-m.observed:
		return err == nil, err
	case <-m.done:
		return false, failure.New(failure.Unknown, "connector_transport_ended")
	case <-ctx.Done():
		return false, failure.New(failure.Unknown, "context")
	}
}

// Call hands its request to the test, which says when its outcome arrives and
// when the call returns.
func (m *member) Call(_ context.Context, call clientport.MemberCall) (clientport.MemberAnswer, error) {
	one := request{call, make(chan struct{})}
	m.requests <- one
	<-one.returns
	return clientport.MemberAnswer{Status: "ok"}, nil
}

type request struct {
	clientport.MemberCall
	returns chan struct{}
}

func (m *member) Leave(_ context.Context, unresolved bool) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.left = append(m.left, unresolved)
	if len(m.leaves) == 0 {
		return unresolved, nil
	}
	err := m.leaves[0]
	m.leaves = m.leaves[1:]
	return unresolved, err
}

func (m *member) Capabilities() []string { return []string{"one"} }

func (m *member) Done() <-chan struct{} { return m.done }

func (m *member) end() { m.once.Do(func() { close(m.done) }) }

func (m *member) Close() error {
	m.end()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed++
	return nil
}

// entry opens one member and one registry, or fails at the named step.
type entry struct {
	*member
	fails   string
	session capabilityport.ToolSession
	settled int
	// call is what the only tool does.
	call func(context.Context, []byte) []byte
}

func (e *entry) Load(file string) (clientport.MemberLaunch, error) {
	if e.fails == "load" {
		return clientport.MemberLaunch{}, errStep
	}
	return clientport.MemberLaunch{SHA256: "digest of " + file,
		Opened: connector.Opened{Execution: identity.Execution{TaskID: "task"}}}, nil
}

var errStep = failure.New(failure.Unavailable, "step")

type members struct {
	*entry
}

func (e members) Open(context.Context, connector.Endpoint) (clientport.Member, error) {
	if e.fails == "open" {
		return nil, errStep
	}
	return e.member, nil
}

type tools struct {
	*entry
}

func (e tools) List() []byte { return []byte("the tools") }

func (e tools) Call(ctx context.Context, params capabilityport.CallParams) ([]byte, error) {
	return e.call(ctx, params.Arguments), nil
}

func (e tools) Open(_ context.Context, session capabilityport.ToolSession) (*capabilityport.ToolOpenResult, error) {
	if e.fails == "tools" {
		return nil, errStep
	}
	e.session = session
	return &capabilityport.ToolOpenResult{
		Registry: e,
		Settle:   func(context.Context) { e.settled++ },
	}, nil
}

func opening(t *testing.T, fails string) (*entry, *fake.Timers, *Capability) {
	t.Helper()
	e := &entry{
		fails: fails,
		member: &member{
			observed: make(chan error, 4),
			requests: make(chan request),
			done:     make(chan struct{}),
		},
	}
	timers := &fake.Timers{}
	opener, err := New(Deps{
		Entry:     members{e},
		Tools:     tools{e},
		Timers:    timers,
		Deadlines: systemclock.System{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return e, timers, opener
}

func started(t *testing.T) (*Session, *entry, *fake.Timers) {
	t.Helper()
	e, timers, opener := opening(t, "")
	opened, err := opener.Open(context.Background(), "file")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.end)
	return opened, e, timers
}

// fire waits for the nth timer of a length and lets it pass.
func fire(t *testing.T, timers *fake.Timers, length time.Duration, nth int) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		seen := 0
		for i, d := range timers.Durations() {
			if d == length {
				if seen++; seen == nth {
					if !timers.Fire(i, time.Time{}) {
						t.Fatal("the timer was withdrawn", length)
					}
					return
				}
			}
		}
	}
	t.Fatal("no timer", length)
}

// work is one call: its answers are the status and the code.
type work struct {
	effect    bool
	operation string
	run       func(context.Context, capabilityport.ToolAttempt) *document.Object
	finished  int
	resent    bool
}

func (w *work) Effect() capabilityport.ToolEffect {
	return capabilityport.ToolEffect{
		Effect:      w.effect,
		Changes:     w.effect,
		Family:      "family",
		OperationID: w.operation,
	}
}

func (w *work) Run(ctx context.Context, attempt capabilityport.ToolAttempt) *document.Object {
	if w.run == nil {
		return said("ok", "")
	}
	return w.run(ctx, attempt)
}

func (w *work) Fail(params capabilityport.FailParams) *document.Object {
	return said(params.Status, params.Code)
}

func said(status, code string) *document.Object {
	return document.New(document.Pair{
		Key:   "status",
		Value: status,
	}, document.Pair{
		Key:   "code",
		Value: code,
	})
}

func (w *work) Finish(_ context.Context, params capabilityport.ToolFinishParams) *document.Object {
	w.finished++
	w.resent = params.Attempt.Resent
	return params.Answer
}

func shown(answer *document.Object) []byte {
	return []byte(answer.Text("status") + " " + answer.Text("code"))
}

// run gives the result of a call that reached the tools.
func run(call *Call) string {
	result, err := call.Run()
	if err != nil {
		return err.Error()
	}
	return string(result)
}

func pass(session *Session, e *entry, w *work, before func(*Call)) string {
	e.call = func(ctx context.Context, _ []byte) []byte {
		return shown(e.session.Gate.Pass(ctx, w))
	}
	call := session.Enter("tool", nil)
	if before != nil {
		before(call)
	}
	return run(call)
}

func TestNewRequiresEveryDependency(t *testing.T) {
	_, _, opener := opening(t, "")
	for name, omit := range map[string]func(*Deps){
		"Entry":     func(d *Deps) { d.Entry = nil },
		"Tools":     func(d *Deps) { d.Tools = nil },
		"Timers":    func(d *Deps) { d.Timers = nil },
		"Deadlines": func(d *Deps) { d.Deadlines = nil },
	} {
		deps := opener.dependencies
		omit(&deps)
		if got, err := New(deps); got != nil || err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("missing %s: %v, %v", name, got, err)
		}
	}
}
