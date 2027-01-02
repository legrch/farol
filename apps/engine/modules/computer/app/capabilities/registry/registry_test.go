package registry

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
)

// golden is what the server that this one replaces was recorded to say.
const golden = "../../../../../../../tests/fixtures/mcp-golden/"

func read(t testing.TB, file string) any {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	value, err := document.Decode(raw)
	if err != nil {
		t.Fatal(file, err)
	}
	return value
}

func object(value any) *document.Object {
	found, _ := value.(*document.Object)
	return found
}

func texts(list []any) (out []string) {
	for _, value := range list {
		text, _ := value.(string)
		out = append(out, text)
	}
	return out
}

// binder holds what each placeholder of one recording stands for in this run.
type binder struct {
	forward map[string]string
	back    map[string]string
}

var (
	placeholder = regexp.MustCompile(`<(UUID|WIRE|TIME|DEADLINE)(?:_\d+)?>`)
	run         = regexp.MustCompile(`<RUN:([^:>]+):(\d+)>`)
	forms       = map[string]*regexp.Regexp{
		"UUID":     regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`),
		"TIME":     regexp.MustCompile(`^\d+`),
		"DEADLINE": regexp.MustCompile(`^\d+`),
	}
)

func expanded(text string) string {
	return run.ReplaceAllStringFunc(text, func(found string) string {
		parts := run.FindStringSubmatch(found)
		count, _ := strconv.Atoi(parts[2])
		return strings.Repeat(parts[1], count)
	})
}

// match compares a recorded text with one of this run, byte for byte but for
// the placeholders, each of which must stand for one thing only.
func (b *binder) match(want, got string) error {
	want = expanded(want)
	at := 0
	for _, found := range append(placeholder.FindAllStringSubmatchIndex(want, -1), nil) {
		end := len(want)
		if found != nil {
			end = found[0]
		}
		if part := want[at:end]; !strings.HasPrefix(got, part) || found == nil && got != part {
			same := 0
			for same < min(len(part), len(got)) && part[same] == got[same] {
				same++
			}
			return fmt.Errorf("differs\nwant …%.300s\ngot  …%.300s", part[max(0, same-40):], got[max(0, same-40):])
		} else if found == nil {
			return nil
		} else {
			got = got[len(part):]
		}
		at = found[1]
		name, value := want[found[0]:found[1]], forms[want[found[2]:found[3]]].FindString(got)
		if value == "" || b.forward[name] != "" && b.forward[name] != value ||
			strings.HasPrefix(name, "<UUID") && b.back[value] != "" && b.back[value] != name {
			return fmt.Errorf("%s is %.40q, was %q", name, got, b.forward[name])
		}
		b.forward[name], b.back[value] = value, name
		got = got[len(value):]
	}
	return nil
}

// fill gives a recorded text the values of this run.
func (b *binder) fill(text string) string {
	return placeholder.ReplaceAllStringFunc(expanded(text), func(name string) string {
		if value := b.forward[name]; value != "" {
			return value
		}
		return name
	})
}

// exchange is one request the engine is to get, and its answer.
type exchange struct {
	method      string
	operationID string
	body        string
	reply       *document.Object
	err         error
}

// engine answers as recorded and nothing else.
type engine struct {
	t            testing.TB
	mu           sync.Mutex
	binder       *binder
	capabilities []string
	exchanges    []exchange
	// again gives the last exchange to every further request.
	again bool
	// anything takes a request that was not recorded.
	anything bool
	asked    []string
	// ended says that an answer never came because the connection ended.
	ended bool
}

func (e *engine) Join(context.Context, string) error            { return nil }
func (e *engine) Observe(context.Context, func()) (bool, error) { return false, nil }
func (e *engine) Leave(_ context.Context, unresolved bool) (bool, error) {
	return unresolved, nil
}
func (e *engine) Capabilities() []string { return e.capabilities }
func (e *engine) Done() <-chan struct{}  { return nil }
func (e *engine) Close() error           { return nil }

func (e *engine) Call(_ context.Context, call clientport.MemberCall) (clientport.MemberAnswer, error) {
	e.mu.Lock()
	e.asked = append(e.asked, call.Method)
	if len(e.exchanges) == 0 {
		e.mu.Unlock()
		e.t.Errorf("asked %s %s beyond the recording", call.Method, call.Body)
		return clientport.MemberAnswer{}, failure.New(failure.Unknown, "connector_transport_ended")
	}
	next := e.exchanges[0]
	if len(e.exchanges) > 1 || !e.again {
		e.exchanges = e.exchanges[1:]
	} else {
		// Each further look has a request ID of its own.
		for _, name := range placeholder.FindAllString(next.body, -1) {
			delete(e.binder.back, e.binder.forward[name])
			delete(e.binder.forward, name)
		}
	}
	if e.anything {
		next.method, next.operationID, next.body = call.Method, call.OperationID, string(call.Body)
	}
	if next.method != call.Method || next.operationID != call.OperationID {
		e.t.Errorf("asked %s %q, recorded %s %q", call.Method, call.OperationID, next.method, next.operationID)
	}
	if err := e.binder.match(next.body, string(call.Body)); err != nil {
		e.t.Errorf("body of %s %v", call.Method, err)
	}
	e.mu.Unlock()
	if next.err != nil {
		var classified *failure.Error
		e.ended = errors.As(next.err, &classified) && slices.Contains([]string{"connector_transport_ended", "connector_protocol_violation"}, classified.Code())
		return clientport.MemberAnswer{}, next.err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	answer := clientport.MemberAnswer{
		Status:              next.reply.Text("status"),
		Code:                next.reply.Text("code"),
		RefusalReason:       next.reply.Text("refusalReason"),
		NativeRefusalReason: next.reply.Text("nativeRefusalReason"),
	}
	if data, held := next.reply.Member("data"); held {
		answer.Data = []byte(e.binder.fill(string(document.Compact(data))))
	}
	return answer, nil
}

// compare matches a result while other calls may still be answered.
func (e *engine) compare(want any, got string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.binder.match(string(document.Compact(want)), got)
}

// ids gives each call another UUID.
type ids struct {
	mu   sync.Mutex
	next int
}

func (s *ids) NewID() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return fmt.Sprintf("%08x-0000-4000-9000-%012x", s.next, s.next), nil
}

// paced is a clock that moves only when somebody waits.
type paced struct {
	mu  sync.Mutex
	now time.Time
}

func (c *paced) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *paced) Timer(wait time.Duration) (<-chan time.Time, func() bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(wait)
	tick := make(chan time.Time, 1)
	tick <- c.now
	return tick, func() bool { return false }
}

func (c *paced) Ticker(time.Duration) (<-chan time.Time, func()) { panic("no ticker here") }

// recorder answers from a recording.
type recorder struct {
	engine *engine
	labels map[string]string
	log    *log
}

// log is what a connection recorded.
type log struct {
	mu      sync.Mutex
	begun   []clientport.LogCall
	ended   []*document.Object
	unready bool
	closed  bool
}

func (j recorder) Open(context.Context, clientport.LogOpenParams) (clientport.MemberLog, error) {
	return j, nil
}

func (j recorder) Begin(call clientport.LogCall) func(*document.Object) {
	j.log.mu.Lock()
	defer j.log.mu.Unlock()
	j.log.begun = append(j.log.begun, call)
	return func(answer *document.Object) {
		j.log.mu.Lock()
		defer j.log.mu.Unlock()
		j.log.ended = append(j.log.ended, answer)
	}
}

func (j recorder) Close(context.Context) { j.log.closed = true }

func (j recorder) Label(_ context.Context, id string) string { return j.labels[id] }

func (j recorder) Flush(context.Context, time.Duration) *clientport.FlushResult {
	if j.log.unready {
		return &clientport.FlushResult{
			Writer:      "",
			Diagnostics: nil,
			OK:          false,
		}
	}
	j.engine.mu.Lock()
	defer j.engine.mu.Unlock()
	if len(j.engine.exchanges) == 0 {
		return &clientport.FlushResult{
			Writer:      "writer",
			Diagnostics: []byte("{}"),
			OK:          true,
		}
	}
	decoded, _ := document.Decode([]byte(j.engine.exchanges[0].body))
	writer := object(decoded).Text("writer")
	if strings.HasPrefix(writer, "<TIME>") {
		writer = "1700000000000-ffffffff-0000-4000-9000-000000000000"
	}
	diagnostics, _ := object(decoded).Member("diagnostics")
	return &clientport.FlushResult{
		Writer:      writer,
		Diagnostics: document.Compact(diagnostics),
		OK:          true,
	}
}

// gate passes work as the owner of a connection does. It remembers the effects
// it passed, and says of a read whose connection ended that nothing was read. An
// answer set in fail takes the place of the engine's.
type gate struct {
	engine *engine
	mu     sync.Mutex
	sent   map[string]bool
	fail   func(name string) (status, code string, failed bool)
	over   chan struct{}
	last   capabilityport.ToolEffect
}

func (g *gate) Pass(ctx context.Context, work capabilityport.ToolWork) *document.Object {
	effect := work.Effect()
	name := effect.Family + " " + effect.OperationID
	g.mu.Lock()
	g.last = effect
	attempt := capabilityport.ToolAttempt{
		Resent: effect.Effect && g.sent[name],
		Over:   g.over,
	}
	g.mu.Unlock()
	var answer *document.Object
	status, code, failed := "", "", false
	if g.fail != nil {
		status, code, failed = g.fail(g.named(work))
	}
	if failed {
		answer = work.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  status,
			Code:    code,
		})
	} else {
		answer = work.Run(ctx, attempt)
	}
	if _, held := answer.Member("data"); g.engine.ended && !effect.Changes && !held && answer.Text("status") == "unknown" {
		answer = work.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  "unavailable",
			Code:    answer.Text("code"),
		})
	}
	answer = work.Finish(ctx, capabilityport.ToolFinishParams{
		Attempt: attempt,
		Answer:  answer,
	})
	switch answer.Text("status") {
	case "refused", "unavailable", "unsupported":
	default:
		g.mu.Lock()
		g.sent[name] = effect.Effect
		g.mu.Unlock()
	}
	return answer
}

func (*gate) named(work capabilityport.ToolWork) string { return work.(*attempt).tool.Name }

type session struct {
	*connection
	engine *engine
	clock  *paced
	labels map[string]string
	gate   *gate
	log    *log
}

func open(t testing.TB, capabilities []string, exchanges []exchange) session {
	t.Helper()
	return openCommands(t, capabilities, exchanges, nil, authority.WorkspaceCommands)
}

func openCommands(t testing.TB, capabilities []string, exchanges []exchange, refusal *string, commands authority.Commands) session {
	t.Helper()
	return openClient(t, identity.ChatGPT, capabilities, exchanges, refusal, commands)
}

func openClient(t testing.TB, client identity.Client, capabilities []string, exchanges []exchange, refusal *string, commands authority.Commands) session {
	t.Helper()
	e := &engine{
		t:            t,
		binder:       &binder{map[string]string{}, map[string]string{}},
		capabilities: capabilities,
		exchanges:    exchanges,
	}
	launch := clientport.MemberLaunch{Opened: connector.Opened{
		Commands:     commands,
		ShellRefusal: refusal,
		Endpoint: connector.Endpoint{Binding: identity.Binding{
			BuildID:             "build",
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: "1",
		}},
		Execution: identity.Execution{
			OwnerID:       "owner",
			SessionID:     "session",
			TaskID:        "task",
			TaskEpoch:     "1",
			ParticipantID: "participant",
			TurnID:        "turn",
			Generation:    "1",
		},
	}}
	s := session{
		engine: e,
		clock:  &paced{now: time.UnixMilli(1700000000000)},
		labels: map[string]string{},
		gate: &gate{
			engine: e,
			sent:   map[string]bool{},
			over:   make(chan struct{}),
		},
		log: &log{},
	}
	opened, err := New(Deps{
		Client: client,
		Shapes: connectorclient.Shapes{},
		IDs:    &ids{},
		Timers: s.clock,
		Clock:  s.clock,
		Logs:   recorder{e, s.labels, s.log},
	}).Open(context.Background(), capabilityport.ToolSession{
		Launch: launch,
		Member: e,
		Gate:   s.gate,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.connection = opened.Registry.(*connection)
	if opened.Settle(context.Background()); !s.log.closed {
		t.Fatal("settling does not close the log")
	}
	return s
}

// call asks for a tool and compares its result with the recorded one.
func (s session) call(t testing.TB, name string, arguments []byte, want any) {
	t.Helper()
	got, err := s.Call(context.Background(), capabilityport.CallParams{
		Name:      name,
		Arguments: arguments,
	})
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	if err := s.engine.compare(want, string(got)); err != nil {
		t.Errorf("%s %.200s: %v", name, arguments, err)
	}
}

// recording is one transcript of the golden fixtures.
type recording struct {
	capabilities []string
	exchanges    []exchange
	labels       map[string]string
	calls        []*document.Object // params of tools/call, in order
	results      []*document.Object // as answered, nil where none came
	waits        []string
}

func recorded(t testing.TB, transcript *document.Object) recording {
	t.Helper()
	out := recording{labels: map[string]string{}}
	frames := transcript.List("socket")
	answers := map[string]*document.Object{}
	for _, value := range frames {
		if entry := object(value); entry.Text("from") == "engine" && entry.At("frame.result") != nil {
			answers[entry.Text("frame.id")] = entry.At("frame.result")
		}
	}
	for _, value := range frames {
		entry := object(value)
		frame := entry.At("frame")
		method := frame.Text("method")
		if entry.Text("from") != "server" || method == "" {
			continue
		}
		answer := answers[frame.Text("id")]
		switch {
		case method == "core.handshake":
			out.capabilities = texts(answer.List("data.capabilities"))
		case method == "operation.log.labels":
			for _, workspace := range answer.List("data.workspaces") {
				out.labels[object(workspace).Text("id")] = object(workspace).Text("label")
			}
		case strings.HasPrefix(method, "computer.member."), strings.HasPrefix(method, "operation.log.") && method != "operation.log.lookup":
		default:
			next := exchange{
				method:      method,
				operationID: frame.Text("params.operationId"),
				body:        string(document.Compact(frame.At("params.body"))),
				reply:       answer,
			}
			if answer == nil {
				next.err = failure.New(failure.Unknown, "connector_transport_ended")
			}
			out.exchanges = append(out.exchanges, next)
		}
	}
	results := map[string]*document.Object{}
	for _, value := range transcript.List("output") {
		id, _ := object(value).Member("id")
		results[string(document.Compact(id))] = object(value).At("result")
	}
	for _, value := range transcript.List("input") {
		entry := object(value)
		if wait := entry.Text("answeredAfter"); wait != "" {
			out.waits = append(out.waits, wait)
		}
		if line := entry.At("line"); line.Text("method") == "tools/call" {
			id, _ := line.Member("id")
			out.calls, out.results = append(out.calls, line.At("params")), append(out.results, results[string(document.Compact(id))])
		}
	}
	return out
}

func arguments(params *document.Object) []byte {
	value, ok := params.Member("arguments")
	if !ok {
		return nil
	}
	return []byte(expanded(string(document.Compact(value))))
}

func (r recording) open(t testing.TB) session {
	s := open(t, r.capabilities, r.exchanges)
	maps.Copy(s.labels, r.labels)
	return s
}

// Every method the recorded server asked of the engine has a row in the table,
// and so has every tool it listed or was called by.
func TestEveryRecordedToolAndMethodHasARow(t *testing.T) {
	names, methods := map[string]bool{}, map[string]bool{catalogue.TaskResult: true}
	for _, tool := range catalogue.All() {
		names[tool.Name], methods[tool.Method] = true, true
	}
	files, _ := filepath.Glob(golden + "sessions/*.json")
	if len(files) < 17 {
		t.Fatal("transcripts missing", files)
	}
	var walk func(value any)
	walk = func(value any) {
		switch typed := value.(type) {
		case []any:
			for _, item := range typed {
				walk(item)
			}
		case *document.Object:
			if typed.Text("from") == "server" {
				method := typed.Text("frame.method")
				owned := method == "" || strings.HasPrefix(method, "core.") || strings.HasPrefix(method, "computer.member.") ||
					slices.Contains([]string{"operation.log.append", "operation.log.labels", "operation.log.flush"}, method)
				if !owned && !methods[method] {
					t.Errorf("no row asks %s", method)
				}
				return
			}
			if name := typed.Text("params.name"); typed.Text("method") == "tools/call" && !names[name] && name != "golden_unknown" {
				t.Errorf("no row for %s", name)
			}
			for _, key := range typed.Keys() {
				inner, _ := typed.Member(key)
				walk(inner)
			}
		}
	}
	for _, file := range files {
		walk(read(t, file))
	}
	for _, tool := range read(t, golden+"tools-list/all.json").(*document.Object).List("tools") {
		if !names[object(tool).Text("name")] {
			t.Errorf("no row for %s", object(tool).Text("name"))
		}
	}
	if len(names) != 24 {
		t.Errorf("%d rows", len(names))
	}
}
