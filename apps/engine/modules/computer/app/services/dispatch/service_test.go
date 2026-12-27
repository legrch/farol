package dispatch

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
func (m *member) Call(_ context.Context, call client.MemberCall) (client.MemberAnswer, error) {
	one := request{call, make(chan struct{})}
	m.requests <- one
	<-one.returns
	return client.MemberAnswer{Status: "ok"}, nil
}

type request struct {
	client.MemberCall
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
func (m *member) Done() <-chan struct{}  { return m.done }
func (m *member) end()                   { m.once.Do(func() { close(m.done) }) }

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
	session capability.ToolSession
	settled int
	// call is what the only tool does.
	call func(context.Context, []byte) []byte
}

var errStep = failure.New(failure.Unavailable, "step")

func (e *entry) Load(file string) (client.MemberLaunch, error) {
	if e.fails == "load" {
		return client.MemberLaunch{}, errStep
	}
	return client.MemberLaunch{SHA256: "digest of " + file, ChallengeSHA256: "challenge",
		Opened: connector.Opened{Execution: connector.Execution{TaskID: "task"}}}, nil
}

type members struct{ *entry }

func (e members) Open(context.Context, connector.Endpoint) (client.Member, error) {
	if e.fails == "open" {
		return nil, errStep
	}
	return e.member, nil
}

type tools struct{ *entry }

func (e tools) Open(_ context.Context, session capability.ToolSession) (capability.ToolRegistry, func(context.Context), error) {
	if e.fails == "tools" {
		return nil, nil, errStep
	}
	e.session = session
	return e, func(context.Context) { e.settled++ }, nil
}

func (e tools) List() []byte { return []byte("the tools") }

func (e tools) Call(ctx context.Context, _ string, arguments []byte) ([]byte, error) {
	return e.call(ctx, arguments), nil
}

func opening(fails string) (*entry, *fake.Timers, *Service) {
	e := &entry{fails: fails, member: &member{observed: make(chan error, 4), requests: make(chan request), done: make(chan struct{})}}
	timers := &fake.Timers{}
	return e, timers, New(Dependencies{Entry: members{e}, Tools: tools{e}, Timers: timers, WithTimeout: context.WithTimeout})
}

func started(t *testing.T) (*Session, *entry, *fake.Timers) {
	t.Helper()
	e, timers, service := opening("")
	result, err := service.Start(context.Background(), StartCommand{File: "file"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.end)
	return result.Session, e, timers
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

func TestStartJoinsAndOpensTheTools(t *testing.T) {
	session, e, _ := started(t)
	if e.joined != "digest of file" || e.session.Launch.ChallengeSHA256 != "challenge" || e.session.Launch.Opened.Execution.TaskID != "task" || e.session.Member != client.Member(tracked{e.member, session}) || e.session.Gate == nil {
		t.Fatal(e.joined, e.session)
	}
	if got := string(session.Tools()); got != "the tools" {
		t.Fatal(got)
	}
}

func TestAFailedStartLeavesNothingBehind(t *testing.T) {
	for _, c := range []struct {
		fails        string
		closed, left int
	}{{"load", 0, 0}, {"open", 0, 0}, {"join", 1, 0}, {"tools", 1, 1}} {
		t.Run(c.fails, func(t *testing.T) {
			e, _, service := opening(c.fails)
			if c.fails == "join" {
				e.join = errStep
			}
			if _, err := service.Start(context.Background(), StartCommand{}); !errors.Is(err, errStep) {
				t.Fatal(err)
			}
			if e.closed != c.closed || len(e.left) != c.left || slices.Contains(e.left, true) {
				t.Fatal(e.closed, e.left)
			}
		})
	}
}
