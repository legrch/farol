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
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	shapes "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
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
type binder struct{ forward, back map[string]string }

var (
	placeholder = regexp.MustCompile(`<(UUID|WIRE|TIME|DEADLINE)(?:_\d+)?>`)
	run         = regexp.MustCompile(`<RUN:([^:>]+):(\d+)>`)
	forms       = map[string]*regexp.Regexp{
		"UUID": regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`),
		"TIME": regexp.MustCompile(`^\d+`), "DEADLINE": regexp.MustCompile(`^\d+`),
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
	method, operationID, body string
	reply                     *document.Object
	err                       error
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

func (e *engine) Call(_ context.Context, call client.MemberCall) (client.MemberAnswer, error) {
	e.mu.Lock()
	e.asked = append(e.asked, call.Method)
	if len(e.exchanges) == 0 {
		e.mu.Unlock()
		e.t.Errorf("asked %s %s beyond the recording", call.Method, call.Body)
		return client.MemberAnswer{}, failure.New(failure.Unknown, "connector_transport_ended")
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
		return client.MemberAnswer{}, next.err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	answer := client.MemberAnswer{Status: next.reply.Text("status"), Code: next.reply.Text("code"),
		RefusalReason: next.reply.Text("refusalReason"), NativeRefusalReason: next.reply.Text("nativeRefusalReason")}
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

// clock moves only when somebody waits.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Timer(wait time.Duration) (<-chan time.Time, func() bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(wait)
	tick := make(chan time.Time, 1)
	tick <- c.now
	return tick, func() bool { return false }
}

func (c *clock) Ticker(time.Duration) (<-chan time.Time, func()) { panic("no ticker here") }

// journal answers from a recording.
type journal struct {
	engine *engine
	labels map[string]string
	log    *log
}

// log is what a connection recorded.
type log struct {
	mu      sync.Mutex
	begun   []client.JournalCall
	ended   []*document.Object
	unready bool
	closed  bool
}

func (j journal) Open(context.Context, client.Member, wire.Binding) (client.MemberJournal, error) {
	return j, nil
}

func (j journal) Begin(call client.JournalCall) func(*document.Object) {
	j.log.mu.Lock()
	defer j.log.mu.Unlock()
	j.log.begun = append(j.log.begun, call)
	return func(answer *document.Object) {
		j.log.mu.Lock()
		defer j.log.mu.Unlock()
		j.log.ended = append(j.log.ended, answer)
	}
}

func (j journal) Close(context.Context) { j.log.closed = true }

func (j journal) Label(_ context.Context, id string) string { return j.labels[id] }

func (j journal) Flush(context.Context, time.Duration) (string, []byte, bool) {
	if j.log.unready {
		return "", nil, false
	}
	j.engine.mu.Lock()
	defer j.engine.mu.Unlock()
	if len(j.engine.exchanges) == 0 {
		return "writer", []byte("{}"), true
	}
	decoded, _ := document.Decode([]byte(j.engine.exchanges[0].body))
	writer := object(decoded).Text("writer")
	if strings.HasPrefix(writer, "<TIME>") {
		writer = "1700000000000-ffffffff-0000-4000-9000-000000000000"
	}
	diagnostics, _ := object(decoded).Member("diagnostics")
	return writer, document.Compact(diagnostics), true
}

// selected is the Codex turn of the recordings.
func selected() *connector.CodexRead {
	root := connector.CodexRoot{Path: "/work/project", Device: "1", Inode: "2", GitCommonDirectory: "/work/project/.git"}
	return &connector.CodexRead{ThreadID: "thread-1", TurnID: "turn-1", Binding: connector.CodexBinding{
		Provider: "codex", ProfileID: "profile", HostID: "codex", ProjectID: "project", WorkspaceID: "workspace",
		Project: root, Writer: root, ModelAlias: "scripted", Model: "scripted", ConfigDigest: "synthetic",
	}}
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
	last   capability.ToolEffect
}

func (g *gate) Pass(ctx context.Context, work capability.ToolWork) *document.Object {
	effect := work.Effect()
	name := effect.Family + " " + effect.OperationID
	g.mu.Lock()
	g.last = effect
	attempt := capability.ToolAttempt{Resent: effect.Effect && g.sent[name], Over: g.over}
	g.mu.Unlock()
	var answer *document.Object
	status, code, failed := "", "", false
	if g.fail != nil {
		status, code, failed = g.fail(g.named(work))
	}
	if failed {
		answer = work.Fail(attempt, status, code)
	} else {
		answer = work.Run(ctx, attempt)
	}
	if _, held := answer.Member("data"); g.engine.ended && !effect.Changes && !held && answer.Text("status") == "unknown" {
		answer = work.Fail(attempt, "unavailable", answer.Text("code"))
	}
	answer = work.Finish(ctx, attempt, answer)
	switch answer.Text("status") {
	case "refused", "unavailable", "unsupported":
	default:
		g.mu.Lock()
		g.sent[name] = effect.Effect
		g.mu.Unlock()
	}
	return answer
}

func (*gate) named(work capability.ToolWork) string { return work.(*attempt).tool.Name }

type session struct {
	*Registry
	engine *engine
	clock  *clock
	labels map[string]string
	gate   *gate
	log    *log
}

func open(t testing.TB, capabilities []string, exchanges []exchange) session {
	t.Helper()
	return openWithShell(t, capabilities, exchanges, nil)
}

func openWithShell(t testing.TB, capabilities []string, exchanges []exchange, refusal *string) session {
	t.Helper()
	return openCommands(t, capabilities, exchanges, refusal, authority.WorkspaceCommands)
}

func openCommands(t testing.TB, capabilities []string, exchanges []exchange, refusal *string, commands authority.Commands) session {
	t.Helper()
	e := &engine{t: t, binder: &binder{map[string]string{}, map[string]string{}}, capabilities: capabilities, exchanges: exchanges}
	launch := client.MemberLaunch{Opened: connector.Opened{Commands: commands, ShellRefusal: refusal,
		Endpoint:  connector.Endpoint{Binding: wire.Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "1"}},
		Execution: wire.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1"},
	}}
	if slices.Contains(capabilities, "task.codex.selected.read") {
		launch.Opened.CodexRead = selected()
	}
	s := session{engine: e, clock: &clock{now: time.UnixMilli(1700000000000)}, labels: map[string]string{},
		gate: &gate{engine: e, sent: map[string]bool{}, over: make(chan struct{})}, log: &log{}}
	registry, settle, err := NewEntry(Dependencies{Shapes: shapes.Shapes{}, IDs: &ids{}, Timers: s.clock, Clock: s.clock,
		Journals: journal{e, s.labels, s.log}}).Open(context.Background(), capability.ToolSession{Launch: launch, Member: e, Gate: s.gate})
	if err != nil {
		t.Fatal(err)
	}
	s.Registry = registry.(*Registry)
	if settle(context.Background()); !s.log.closed {
		t.Fatal("settling does not close the log")
	}
	return s
}

// call asks for a tool and compares its result with the recorded one.
func (s session) call(t testing.TB, name string, arguments []byte, want any) {
	t.Helper()
	got, err := s.Call(context.Background(), name, arguments)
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
			next := exchange{method: method, operationID: frame.Text("params.operationId"), body: string(document.Compact(frame.At("params.body"))), reply: answer}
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

// The transcripts of one call after another, with every byte of every request
// and of every result.
func TestTranscripts(t *testing.T) {
	for _, name := range []string{"validation", "tools-success", "engine-refusal", "engine-unavailable", "read-only", "resent", "task-receipts"} {
		t.Run(name, func(t *testing.T) {
			transcript := object(read(t, golden+"sessions/"+name+".json"))
			cases := map[string]*document.Object{"": transcript}
			if transcript.At("socket") == nil && len(transcript.List("socket")) == 0 {
				cases = map[string]*document.Object{}
				for _, key := range transcript.Keys() {
					value, _ := transcript.Member(key)
					cases[key] = object(value)
				}
			}
			for key, transcript := range cases {
				r := recorded(t, transcript)
				if len(r.calls) == 0 {
					t.Fatal("no call in", key)
				}
				s := r.open(t)
				for i, params := range r.calls {
					s.call(t, params.Text("name"), arguments(params), r.results[i])
				}
				if left := len(s.engine.exchanges); left != 0 {
					t.Errorf("%s: %d recorded requests were not sent", key, left)
				}
			}
		})
	}
}

func TestListIsTheRecordedOne(t *testing.T) {
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	want := document.Compact(read(t, golden+"tools-list/all.json"))
	if got := r.open(t).List(); string(got) != string(want) {
		t.Errorf("got %s", got)
	}
}

func TestCallsThatReachNoTool(t *testing.T) {
	s := open(t, nil, nil)
	for name, test := range map[string]struct {
		tool, arguments string
		want            error
	}{
		"unknown":    {"golden_unknown", "{}", capability.ErrUnknownTool},
		"not served": {"computer_shell_start", "{}", capability.ErrUnknownTool},
		"array":      {"computer_workspace_list", "[]", capability.ErrArguments},
		"null":       {"computer_workspace_list", "null", capability.ErrArguments},
		"no JSON":    {"computer_workspace_list", "{", capability.ErrArguments},
		"two values": {"computer_workspace_list", "{}{}", capability.ErrArguments},
	} {
		if out, err := s.Call(context.Background(), test.tool, []byte(test.arguments)); !errors.Is(err, test.want) || out != nil {
			t.Errorf("%s: %s %v", name, out, err)
		}
	}
}

func TestAnUnusableEngineIsRefused(t *testing.T) {
	for _, test := range []struct {
		capabilities []string
		codex        *connector.CodexRead
		want         error
	}{
		{[]string{"computer.process.start"}, nil, catalogue.ErrProcesses},
		{nil, selected(), catalogue.ErrCodex},
		{[]string{"task.codex.selected.read"}, &connector.CodexRead{Binding: connector.CodexBinding{Provider: "codex", HostID: "codex", ProfileID: "other"}}, catalogue.ErrCodex},
	} {
		launch := client.MemberLaunch{Opened: connector.Opened{CodexRead: test.codex}}
		opened := capability.ToolSession{Launch: launch, Member: &engine{capabilities: test.capabilities}}
		if r, _, err := NewEntry(Dependencies{}).Open(context.Background(), opened); !errors.Is(err, test.want) || r != nil {
			t.Errorf("%v: %v", test.capabilities, err)
		}
	}
}

// Every method the recorded server asked of the engine has a row in the table,
// and so has every tool it listed or was called by.
func TestEveryRecordedToolAndMethodHasARow(t *testing.T) {
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	offer, err := catalogue.Judge(r.capabilities, true)
	if err != nil {
		t.Fatal(err)
	}
	names, methods := map[string]bool{}, map[string]bool{catalogue.TaskResult: true}
	for _, tool := range catalogue.Served(offer) {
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
	if len(names) != 23 {
		t.Errorf("%d rows", len(names))
	}
}

// An engine that changes files or runs commands tells connectors apart by their
// generation, so zero is none.
func TestAZeroGenerationIsRefusedForEffects(t *testing.T) {
	changes := []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.mutation.read"}
	runs := []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	for name, c := range map[string]struct {
		capabilities []string
		generation   string
		refused      bool
	}{
		"changes": {changes, "0", true}, "commands": {runs, "0", true}, "both": {slices.Concat(changes, runs), "00", true},
		"no number": {changes, "", true}, "reads": {nil, "0", false}, "a generation": {changes, "1", false},
	} {
		launch := client.MemberLaunch{}
		launch.Opened.Endpoint.Binding.ConnectorGeneration = c.generation
		_, err := judged(capability.ToolSession{Launch: launch, Member: &engine{capabilities: c.capabilities}})
		if c.refused != (err != nil) || err != nil && failure.Of(err) != failure.Refused {
			t.Error(name, err)
		}
	}
}
