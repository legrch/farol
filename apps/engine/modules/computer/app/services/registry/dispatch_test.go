package registry

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The order of the calls behind failure-words.json, whose rows name the engine's
// answer and the words the caller was given.
func TestFailureWords(t *testing.T) {
	success := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	arguments := map[string][]byte{}
	for _, params := range success.calls {
		if raw, ok := params.Member("arguments"); ok && arguments[params.Text("name")] == nil {
			arguments[params.Text("name")] = document.Compact(raw)
		}
	}
	rows := read(t, golden+"failure-words.json").([]any)
	if len(rows) != 267 {
		t.Fatal(len(rows), "rows")
	}
	s := open(t, success.capabilities, nil)
	operation := 0
	for i, value := range rows {
		row := object(value)
		tool := row.Text("tool")
		decoded, _ := document.Decode(arguments[tool])
		input := object(decoded)
		if input == nil {
			t.Fatal("no arguments for", tool)
		}
		// The last three pairs send an operation ID again; every other row has one
		// of its own.
		if i < len(rows)-6 || (len(rows)-i)%2 == 0 {
			operation++
		}
		if tool != "computer_shell_read" && tool != "computer_shell_cancel" && input.Text("operationId") != "" {
			id := operationID(operation)
			input = input.With("operationId", id)
		}
		if tool == "computer_shell_start" {
			input = input.With("write", true)
		}
		status := row.Text("engine.status")
		if status == "" {
			status = "refused"
		}
		s.engine.exchanges = []exchange{{reply: row.At("engine").With("status", status)}}
		s.engine.anything = true
		raw, err := s.Call(context.Background(), tool, document.Compact(input))
		if err != nil {
			t.Fatal(tool, err)
		}
		decoded, _ = document.Decode(raw)
		answer := object(decoded).At("structuredContent")
		for _, name := range []string{"status", "code", "message"} {
			if answer.Text(name) != row.Text(name) {
				t.Errorf("%d %s %s\n%s %q\nwant %q", i, tool, document.Compact(row.At("engine")), name, answer.Text(name), row.Text(name))
			}
		}
	}
}

func operationID(n int) string {
	id, _ := (&ids{next: n}).NewID()
	return id
}

// How a look at a running command waits, by the test's own clock.
func TestLooksAtACommand(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/shell-read.json"))
	for _, name := range transcripts.Keys() {
		value, _ := transcripts.Member(name)
		r := recorded(t, object(value))
		s := r.open(t)
		for i, params := range r.calls {
			s.engine.again = r.waits[i] != "< 1 s"
			began := s.clock.Now()
			s.call(t, params.Text("name"), arguments(params), r.results[i])
			waited := s.clock.Now().Sub(began)
			within := map[string]bool{"< 1 s": waited < time.Second, "1 to 8 s": waited >= time.Second && waited < lookTime, "8 s or more": waited == lookTime}
			if !within[r.waits[i]] {
				t.Errorf("%s: waited %v, recorded %s", name, waited, r.waits[i])
			}
		}
	}
}

// A body past the engine's bound is refused here, before anything is sent.
func TestOversizedArguments(t *testing.T) {
	value, _ := object(read(t, golden+"sessions/oversized.json")).Member("arguments past the request bound of the engine")
	r := recorded(t, object(value))
	s := r.open(t)
	for i, params := range r.calls {
		s.call(t, params.Text("name"), arguments(params), r.results[i])
	}
	if len(r.calls) != 2 || len(s.engine.asked) != 0 {
		t.Error(len(r.calls), s.engine.asked)
	}
}

// A request is sent once, whatever becomes of it, and only what was proven not
// to be sent is a refusal.
func TestNothingIsSentAgain(t *testing.T) {
	write := `{"operationId":"write-1","workspaceId":"workspace","relativePath":"a.ts","content":"x","expectedSha256":null}`
	start := `{"operationId":"write-1","workspaceId":"workspace","relativeCwd":".","command":"true","write":false}`
	task := `{"operationId":"00000000-0000-4000-8000-000000000003","projectId":"project","expectedRevision":"` + strings.Repeat("a", 40) + `","message":"m"}`
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	for _, test := range []struct {
		kind                failure.Kind
		code                string
		write, start, tasks string
	}{
		{failure.Unavailable, "connector_unavailable", "refused", "refused", "refused"},
		{failure.Unavailable, "backpressure", "refused", "refused", "refused"},
		{failure.Refused, "connector_member_left", "refused", "refused", "refused"},
		{failure.Refused, "invalid_request", "refused", "refused", "refused"},
		{failure.Refused, "connector_call_cancelled", "refused", "refused", "refused"},
		{failure.Refused, "duplicate_operation_id", "unknown", "unknown", "unknown"},
		{failure.Unknown, "connector_transport_ended", "unknown", "unknown", "unknown"},
		{failure.Unknown, "connector_protocol_violation", "unknown", "unknown", "unknown"},
	} {
		for tool, call := range map[string][2]string{
			"computer_workspace_write": {write, test.write}, "computer_shell_start": {start, test.start}, "coding_task_create": {task, test.tasks},
		} {
			s := open(t, r.capabilities, []exchange{{err: failure.New(test.kind, test.code)}})
			s.engine.anything = true
			raw, err := s.Call(context.Background(), tool, []byte(call[0]))
			if err != nil || !strings.Contains(string(raw), `"status":"`+call[1]+`"`) || len(s.engine.asked) != 1 {
				t.Errorf("%s %s: %s %v", tool, test.code, raw, err)
			}
			// The first one may be running: nothing tells the caller to repeat it
			// under another operation ID.
			if test.code == "duplicate_operation_id" && strings.Contains(string(raw), "needs a new operationId") {
				t.Errorf("%s advises a repeat: %s", tool, raw)
			}
		}
	}
}

// The corpus was recorded from the TypeScript server and bridges of commit
// 8d2162147 with zod 4.6.5: calls with arguments and engine answers of many
// forms, what was sent for each and what the caller was given. FAROL_MCP_CORPUS
// names a longer one.
func TestCorpus(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.jsonl")
	if more := os.Getenv("FAROL_MCP_CORPUS"); more != "" {
		files = append(files, more)
	}
	calls := 0
	for _, file := range files {
		opened, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(opened)
		lines.Buffer(nil, 64<<20)
		for lines.Scan() {
			decoded, err := document.Decode(lines.Bytes())
			if err != nil {
				t.Fatal(file, err)
			}
			calls += replayed(t, object(decoded))
		}
		if err := lines.Err(); err != nil {
			t.Fatal(err)
		}
		_ = opened.Close()
	}
	if calls < 1000 {
		t.Errorf("%d calls", calls)
	}
}

func replayed(t *testing.T, line *document.Object) int {
	s := open(t, texts(line.List("capabilities")), nil)
	labels := line.At("labels")
	for _, id := range labels.Keys() {
		s.labels[id] = labels.Text(id)
	}
	calls := line.List("calls")
	for _, value := range calls {
		call := object(value)
		for _, asked := range call.List("exchanges") {
			one := object(asked)
			next := exchange{method: one.Text("method"), operationID: one.Text("operationId"), body: string(document.Compact(one.At("body"))), reply: one.At("reply")}
			if fault := one.At("error"); fault != nil {
				kind := map[string]failure.Kind{"unknown": failure.Unknown, "refused": failure.Refused, "unavailable": failure.Unavailable}[fault.Text("state")]
				next.err = failure.New(kind, fault.Text("code"))
			}
			s.engine.exchanges = append(s.engine.exchanges, next)
		}
		raw := []byte(call.Text("raw"))
		name := call.Text("name")
		if call.At("error") != nil {
			if out, err := s.Call(context.Background(), name, raw); err == nil {
				t.Errorf("%s %s: %s", name, raw, out)
			}
			continue
		}
		// The recorder asked once where the server asks again until it is taken.
		s.engine.again, s.engine.ended = s.tools[name].Family == catalogue.Diagnostic, false
		s.call(t, name, raw, call.At("result"))
		s.clock.now = time.UnixMilli(1700000000000)
		if s.engine.again && len(s.engine.exchanges) == 1 {
			s.engine.exchanges = nil
		}
		if left := len(s.engine.exchanges); left != 0 {
			t.Errorf("%s %.300s: %d requests not sent", name, raw, left)
			s.engine.exchanges = nil
		}
	}
	return len(calls)
}

// A look ends with the answer it has when nobody waits for it any more.
func TestALookEndsWithItsConnection(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/shell-read.json"))
	tried := 0
	for i, wait := range []string{"8 s or more"} {
		for _, name := range transcripts.Keys() {
			value, _ := transcripts.Member(name)
			r := recorded(t, object(value))
			if r.waits[0] != wait || len(r.calls) != 1 {
				continue
			}
			tried++
			s := r.open(t)
			s.engine.again = true
			close(s.gate.over)
			if _, err := s.Call(context.Background(), r.calls[0].Text("name"), arguments(r.calls[0])); err != nil || len(s.engine.asked) != 1 {
				t.Errorf("%d %s: asked %d times, %v", i, name, len(s.engine.asked), err)
			}
		}
	}
	if tried == 0 {
		t.Error("no recorded look lasts")
	}
}

// Only a look into the log that nobody took is asked again, for five seconds.
func TestLooksIntoTheLog(t *testing.T) {
	const look = `{"requestId":"00000000-0000-4000-8000-000000000001","workspaceId":"workspace"}`
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	tool, input := "", []byte(nil)
	for _, params := range r.calls {
		if s := r.open(t); s.tools[params.Text("name")].Family == catalogue.Diagnostic {
			tool, input = params.Text("name"), arguments(params)
		}
	}
	if tool == "" {
		t.Fatal("no recorded look like", look)
	}
	answered := func(status, code string) exchange {
		return exchange{reply: document.New(pair("status", status), pair("code", code))}
	}
	for name, test := range map[string]struct {
		exchanges []exchange
		again     bool
		asked     int
		lookup    string
	}{
		"never taken":  {[]exchange{answered("unavailable", "handler_backpressure")}, true, 200, "unavailable"},
		"never sent":   {[]exchange{{err: failure.New(failure.Unavailable, "backpressure")}}, true, 200, "unavailable"},
		"taken later":  {[]exchange{answered("unavailable", "capability_unavailable"), answered("unavailable", "other")}, false, 2, "unavailable"},
		"lost":         {[]exchange{{err: failure.New(failure.Unknown, "response_timeout")}}, false, 1, "unavailable"},
		"log not kept": {nil, false, 0, "incomplete"},
	} {
		s := open(t, r.capabilities, test.exchanges)
		s.engine.anything, s.engine.again, s.log.unready = true, test.again, test.lookup == "incomplete"
		raw, err := s.Call(context.Background(), tool, input)
		if err != nil || len(s.engine.asked) != test.asked || !strings.Contains(string(raw), `"lookup":"`+test.lookup+`"`) {
			t.Errorf("%s: asked %d times, %s %v", name, len(s.engine.asked), raw, err)
		}
	}
}
