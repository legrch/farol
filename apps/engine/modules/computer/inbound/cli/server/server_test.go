package server

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	dispatchcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/dispatch"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/pkg/clock"
)

// engine is an engine and its tools in one: a call named by its arguments waits
// until the test lets it go.
type engine struct {
	done  chan struct{}
	once  sync.Once
	fails error
	held  chan struct{}
	begun chan string
	// listed, where set, is the result of tools/list.
	listed []byte
}

func (e *engine) Load(string) (clientport.MemberLaunch, error) {
	return clientport.MemberLaunch{}, e.fails
}
func (e *engine) Join(context.Context, string) error { return nil }
func (e *engine) Capabilities() []string             { return nil }
func (e *engine) Done() <-chan struct{}              { return e.done }
func (e *engine) Close() error                       { e.once.Do(func() { close(e.done) }); return nil }
func (e *engine) Leave(_ context.Context, unresolved bool) (bool, error) {
	return unresolved, nil
}
func (e *engine) Open(context.Context, connector.Endpoint) (clientport.Member, error) { return e, nil }
func (e *engine) Observe(_ context.Context, asked func()) (bool, error) {
	asked()
	<-e.done
	return false, errors.New("ended")
}
func (e *engine) Call(context.Context, clientport.MemberCall) (clientport.MemberAnswer, error) {
	return clientport.MemberAnswer{}, nil
}

type tools struct {
	*engine
	gate capabilityport.ToolGate
}

func (t tools) Open(_ context.Context, session capabilityport.ToolSession) (*capabilityport.ToolOpenResult, error) {
	return &capabilityport.ToolOpenResult{
		Registry: tools{t.engine, session.Gate},
		Settle:   func(context.Context) {},
	}, nil
}

func (t tools) List() []byte {
	if t.listed != nil {
		return t.listed
	}
	return []byte(`{"tools":[{"name":"a"}]}`)
}

// Call fails as its tool is named.
func (t tools) Call(ctx context.Context, params capabilityport.CallParams) ([]byte, error) {
	switch params.Name {
	case "unknown":
		return nil, capabilityport.ErrUnknownTool
	case "arguments":
		return nil, capabilityport.ErrArguments
	case "broken":
		return nil, errors.New("secret")
	case "panics":
		panic("secret")
	}
	return document.Compact(t.gate.Pass(ctx, work{t.engine, params.Arguments, params.Name})), nil
}

type work struct {
	engine *engine
	body   []byte
	tool   string
}

// The tools "effect" and "refused" change something.
func (w work) Effect() capabilityport.ToolEffect {
	return capabilityport.ToolEffect{Effect: w.tool == "effect" || w.tool == "refused"}
}
func (w work) Run(context.Context, capabilityport.ToolAttempt) *document.Object {
	w.engine.begun <- string(w.body)
	<-w.engine.held
	status := "ok"
	if w.tool == "refused" {
		status = "refused"
	}
	return document.New(document.Pair{
		Key:   "status",
		Value: status,
	}, document.Pair{
		Key:   "asked",
		Value: string(w.body),
	})
}
func (work) Fail(params capabilityport.FailParams) *document.Object {
	return document.New(document.Pair{
		Key:   "status",
		Value: params.Status,
	}, document.Pair{
		Key:   "code",
		Value: params.Code,
	})
}
func (work) Finish(_ context.Context, params capabilityport.ToolFinishParams) *document.Object {
	return params.Answer
}

func newEngine() *engine {
	return &engine{
		done:  make(chan struct{}),
		held:  make(chan struct{}),
		begun: make(chan string, 1000),
	}
}

func (e *engine) run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	opener, err := dispatchcap.New(dispatchcap.Deps{
		Entry:       e,
		Tools:       tools{engine: e},
		Timers:      clock.System{},
		WithTimeout: context.WithTimeout,
	})
	if err != nil {
		panic(err)
	}
	return New(opener).Run(args, in, out, diagnostics)
}

func TestWrongArgumentsAndAFailedStartSayOneFixedLine(t *testing.T) {
	const flag = "--launch-contract"
	for _, args := range [][]string{nil, {flag}, {flag, ""}, {"--other", "file"}, {flag, "file", "more"}, {flag + "=file"}, {flag, "file"}} {
		e := newEngine()
		e.fails = errors.New("secret /path")
		var diagnostics bytes.Buffer
		in, _ := io.Pipe()
		if code := e.run(args, in, nil, &diagnostics); code != 1 || diagnostics.String() != wordsUnstarted {
			t.Error(args, code, diagnostics.String())
		}
	}
}

// Two hundred calls are under way at once while the client reads nothing, each
// gets its own answer, and nothing of the server stays.
func TestTwoHundredConcurrentCalls(t *testing.T) {
	const calls = 200
	before := runtime.NumGoroutine()
	e := newEngine()
	in, stdin := io.Pipe()
	stdout, out := io.Pipe()
	var diagnostics bytes.Buffer
	code := make(chan int, 1)
	go func() { code <- e.run([]string{"--launch-contract", "file"}, in, out, &diagnostics); _ = out.Close() }()
	for i := range calls {
		if _, err := fmt.Fprintf(stdin, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"a","arguments":{"n":%d}}}`+"\n", i, i); err != nil {
			t.Fatal(err)
		}
	}
	for range calls {
		<-e.begun
	}
	close(e.held)
	var got, wanted []string
	lines := bufio.NewScanner(stdout)
	for i := range calls {
		if !lines.Scan() {
			t.Fatal("the answers ended")
		}
		got = append(got, lines.Text())
		wanted = append(wanted, fmt.Sprintf(`{"result":{"status":"ok","asked":"{\"n\":%d}"},"jsonrpc":"2.0","id":%d}`, i, i))
	}
	slices.Sort(got)
	slices.Sort(wanted)
	if !slices.Equal(got, wanted) {
		t.Fatal(got)
	}
	_ = stdin.Close()
	if lines.Scan() || <-code != 0 || diagnostics.String() != fmt.Sprintf(wordsDrained, false) {
		t.Fatal(lines.Text(), diagnostics.String())
	}
	// A goroutine that has signalled its end may still be returning.
	for deadline := time.Now().Add(20 * time.Second); runtime.NumGoroutine() > before; runtime.Gosched() {
		if time.Now().After(deadline) {
			stacks := make([]byte, 1<<20)
			t.Fatal(string(stacks[:runtime.Stack(stacks, true)]))
		}
	}
}

func TestWhatTheToolsSayBecomesAnAnswer(t *testing.T) {
	const end = `,"resultType":"complete","_meta":{"io.modelcontextprotocol/serverInfo":{"name":"farol-computer","version":"0.1.0-preview.0"}}}`
	for name, answers := range map[string][]string{
		"unknown":   {`"error":{"code":-32602,"message":"Tool unknown not found"}}`, `"error":{"code":-32602,"message":"Tool unknown not found"}}`},
		"arguments": {`"error":{"code":-32602,"message":"Invalid tools/call request: the arguments are not a JSON object"}}`, `"error":{"code":-32602,"message":"Invalid tools/call request: the arguments are not a JSON object"}}`},
		"broken":    {`"error":{"code":-32603,"message":"Internal error"}}`, `"error":{"code":-32603,"message":"Internal error"}}`},
		"panics": {`{"result":{"content":[{"type":"text","text":"computer_mcp_handler_failed"}],"isError":true},`,
			`{"result":{"content":[{"type":"text","text":"computer_mcp_handler_failed"}],"isError":true` + end},
	} {
		for era, params := range []string{`"name":"` + name + `"`, `"name":"` + name + `",` + envelope} {
			e := newEngine()
			stdout, out := io.Pipe()
			in, stdin := io.Pipe()
			done := make(chan int, 1)
			go func() { done <- e.run([]string{"--launch-contract", "file"}, in, out, io.Discard) }()
			if _, err := io.WriteString(stdin, said("1", "tools/call", params)+"\n"); err != nil {
				t.Fatal(err)
			}
			got, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil || !strings.Contains(got, answers[era]) {
				t.Errorf("%s %s %v", name, got, err)
			}
			_ = stdin.Close()
			if code := <-done; code != 0 {
				t.Error(name, code)
			}
		}
	}
}

// A too long line that nobody can answer ends the input: what was read with it
// is not taken.
func TestNothingIsTakenAfterALineThatCannotBeAnswered(t *testing.T) {
	long := strings.Repeat("x", 200)
	call := said("1", "tools/call", `"name":"a"`)
	for name, c := range map[string]struct {
		first string
		calls int
	}{
		"without an ID": {`{"x":"` + long + `"}`, 0},
		"with one":      {`{"id":7,"x":"` + long + `"}`, 1},
	} {
		calls := 0
		s := &server{queue: newQueue(io.Discard, func() {}, func() {})}
		s.protocol = &protocol{
			schemas: newSchemas(),
			send:    func(string, func()) {},
			trouble: func() {},
			call:    func(string, string, []byte, bool) { calls++ },
			cancel:  func(string) {},
		}
		s.read(newReader(strings.NewReader(c.first+"\n"+call+"\n"), 180), make(chan struct{}))
		s.queue.flush(time.Minute)
		if calls != c.calls {
			t.Error(name, calls)
		}
	}
}

// The leave says that an effect has no known outcome where its answer never got
// into the client's stream.
func TestAnAnswerThatWasNotTakenLeavesTheEffectUnresolved(t *testing.T) {
	for name, c := range map[string]struct {
		tool       string
		reads      bool
		unresolved bool
	}{
		"an effect":        {"effect", false, true},
		"an effect taken":  {"effect", true, false},
		"a refused effect": {"refused", false, false},
		"a read":           {"a", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEngine()
			close(e.held)
			in, stdin := io.Pipe()
			stdout, out := io.Pipe()
			t.Cleanup(func() { _ = stdout.Close() })
			taken := make(chan struct{})
			if c.reads {
				go func() {
					_, _ = bufio.NewReader(stdout).ReadString('\n')
					close(taken)
				}()
			}
			var diagnostics bytes.Buffer
			code := make(chan int, 1)
			go func() { code <- e.run([]string{"--launch-contract", "file"}, in, out, &diagnostics) }()
			if _, err := io.WriteString(stdin, said("1", "tools/call", `"name":"`+c.tool+`"`)+"\n"); err != nil {
				t.Fatal(err)
			}
			<-e.begun
			if c.reads {
				<-taken
			}
			_ = stdin.Close()
			if got := <-code; got != 0 || diagnostics.String() != fmt.Sprintf(wordsDrained, c.unresolved) {
				t.Fatal(got, diagnostics.String())
			}
		})
	}
}

// A client that reads nothing while answers pile up is given up: the server
// says so and ends by itself.
func TestAFullQueueEndsTheServer(t *testing.T) {
	e := newEngine()
	close(e.held)
	// Nine of these are more than the queue holds.
	e.listed = []byte(`{"tools":[],"v":"` + strings.Repeat("x", maximumQueued/8) + `"}`)
	in, stdin := io.Pipe()
	stdout, out := io.Pipe()
	t.Cleanup(func() { _, _ = stdout.Close(), stdin.Close() })
	var diagnostics bytes.Buffer
	code := make(chan int, 1)
	go func() { code <- e.run([]string{"--launch-contract", "file"}, in, out, &diagnostics) }()
	go func() {
		// One effect, whose answer is queued first, then the lists.
		lines := said("1", "tools/call", `"name":"effect"`) + "\n"
		if _, err := io.WriteString(stdin, lines); err != nil {
			return
		}
		<-e.begun
		for i := range 9 {
			if _, err := io.WriteString(stdin, said(fmt.Sprint(i+2), "tools/list", "")+"\n"); err != nil {
				return
			}
		}
	}()
	select {
	case got := <-code:
		if got != 0 || diagnostics.String() != wordsTrouble+fmt.Sprintf(wordsDrained, true) {
			t.Fatal(got, diagnostics.String())
		}
	case <-time.After(time.Minute):
		t.Fatal("the server goes on")
	}
}

type written func([]byte)

func (w written) Write(data []byte) (int, error) {
	w(data)
	return len(data), nil
}

// Whoever reads that the transport failed may send another effect at once.
func TestBrokenTakesNothingMoreBeforeItSaysSo(t *testing.T) {
	said := false
	s := &server{}
	s.diagnostics = written(func(data []byte) {
		said = string(data) == wordsTrouble
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed {
			t.Error("a call would still be taken")
		}
	})
	s.broken()
	if !said {
		t.Error("the trouble was not said")
	}
}
