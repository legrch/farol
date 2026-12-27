package server

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/dispatch"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
}

func (e *engine) Load(string) (client.MemberLaunch, error) { return client.MemberLaunch{}, e.fails }
func (e *engine) Join(context.Context, string) error       { return nil }
func (e *engine) Capabilities() []string                   { return nil }
func (e *engine) Done() <-chan struct{}                    { return e.done }
func (e *engine) Close() error                             { e.once.Do(func() { close(e.done) }); return nil }
func (e *engine) Leave(_ context.Context, unresolved bool) (bool, error) {
	return unresolved, nil
}
func (e *engine) Open(context.Context, connector.Endpoint) (client.Member, error) { return e, nil }
func (e *engine) Observe(context.Context) (bool, error) {
	<-e.done
	return false, errors.New("ended")
}
func (e *engine) Call(context.Context, client.MemberCall) (client.MemberAnswer, error) {
	return client.MemberAnswer{}, nil
}

type tools struct {
	*engine
	gate capability.ToolGate
}

func (t tools) Open(_ context.Context, session capability.ToolSession) (capability.ToolRegistry, func(context.Context), error) {
	return tools{t.engine, session.Gate}, func(context.Context) {}, nil
}

func (tools) List([]string) []capability.Tool {
	return []capability.Tool{{Name: "a", Definition: []byte(`{"name":"a"}`)}, {Name: "b", Definition: []byte(`{"name":"b"}`)}}
}

func (t tools) Call(ctx context.Context, _ string, arguments []byte) capability.ToolResult {
	return capability.ToolResult{Body: t.gate.Pass(ctx, work{t.engine, arguments}).Body}
}

type work struct {
	engine *engine
	body   []byte
}

func (work) Effect() capability.ToolEffect { return capability.ToolEffect{} }
func (w work) Run(context.Context, capability.ToolAttempt) (capability.ToolAnswer, error) {
	w.engine.begun <- string(w.body)
	<-w.engine.held
	return capability.ToolAnswer{Status: "ok", Body: w.body}, nil
}
func (work) Fail(_ capability.ToolAttempt, status, code string) capability.ToolAnswer {
	return capability.ToolAnswer{Status: status, Body: []byte(`{"code":"` + code + `"}`)}
}
func (work) Finish(_ context.Context, _ capability.ToolAttempt, answer capability.ToolAnswer) capability.ToolAnswer {
	return answer
}

func newEngine() *engine {
	return &engine{done: make(chan struct{}), held: make(chan struct{}), begun: make(chan string, 1000)}
}

func (e *engine) run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	return New(dispatch.New(dispatch.Dependencies{Entry: e, Tools: tools{engine: e}, Timers: clock.System{}})).Run(args, in, out, diagnostics)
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
		wanted = append(wanted, fmt.Sprintf(`{"result":{"content":[{"type":"text","text":"{\"n\":%d}"}],"structuredContent":{"n":%d}},"jsonrpc":"2.0","id":%d}`, i, i, i))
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

func TestResultsAreShownTwice(t *testing.T) {
	for wanted, result := range map[string]capability.ToolResult{
		`{"content":[{"type":"text","text":"{\"a\":\"\\n\"}"}],"structuredContent":{"a":"\n"}}`: {Body: []byte(`{"a":"\n"}`)},
		`{"content":[{"type":"text","text":"{}"}],"structuredContent":{},"isError":true}`:       {Body: []byte(`{}`), Failed: true},
		`{"content":[{"type":"text","text":"no"}],"isError":true}`:                              {Problem: "no"},
	} {
		if got := shown(result, false); got != wanted {
			t.Error(got)
		}
		if got := shown(result, true); got != strings.TrimSuffix(wanted, "}")+stamp(false)+"}" {
			t.Error(got)
		}
	}
}

func TestRequestIDsAreRandomUUIDs(t *testing.T) {
	shape := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if a, b := requestID(), requestID(); a == b || !shape.MatchString(a) || !shape.MatchString(b) {
		t.Fatal(a, b)
	}
}
