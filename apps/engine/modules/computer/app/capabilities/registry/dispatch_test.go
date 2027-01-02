package registry

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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
	if len(rows) != 250 {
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
		raw, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      tool,
			Arguments: document.Compact(input),
		})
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

// The corpus was recorded from the TypeScript server and bridges of commit
// 8d2162147 with zod 4.6.5: calls with arguments and engine answers of many
// forms, what was sent for each and what the caller was given, but for the
// capabilities of the connection check, which have changed since. FAROL_MCP_CORPUS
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
	if calls < 961 {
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
			next := exchange{
				method:      one.Text("method"),
				operationID: one.Text("operationId"),
				body:        string(document.Compact(one.At("body"))),
				reply:       one.At("reply"),
			}
			if fault := one.At("error"); fault != nil {
				kind := map[string]failure.Kind{
					"unknown":     failure.Unknown,
					"refused":     failure.Refused,
					"unavailable": failure.Unavailable,
				}[fault.Text("state")]
				next.err = failure.New(kind, fault.Text("code"))
			}
			s.engine.exchanges = append(s.engine.exchanges, next)
		}
		raw := []byte(call.Text("raw"))
		name := call.Text("name")
		if call.At("error") != nil {
			if out, err := s.Call(context.Background(), capabilityport.CallParams{
				Name:      name,
				Arguments: raw,
			}); err == nil {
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

// Only the Task route expires. The Computer member stays connected.
type expiringRoute struct {
	*engine
	clock   *paced
	expires time.Time
}

func (r expiringRoute) Call(ctx context.Context, call clientport.MemberCall) (clientport.MemberAnswer, error) {
	if call.Method == "task.handoff.result" && !r.clock.Now().Before(r.expires) {
		return clientport.MemberAnswer{
			Status: "unavailable",
			Code:   "TASK_UNAVAILABLE",
		}, nil
	}
	answer, err := r.engine.Call(ctx, call)
	if call.Method == "task.handoff.status" {
		r.clock.Timer(time.Second)
	}
	return answer, err
}

func TestCombinedReadWithholdsStatusOnTaskExpiry(t *testing.T) {
	success := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	for _, next := range success.exchanges {
		if next.method != "task.handoff.status" {
			continue
		}
		s := open(t, success.capabilities, []exchange{next})
		s.session.Member = expiringRoute{s.engine, s.clock, s.clock.Now().Add(time.Second)}
		raw, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      "coding_task_status",
			Arguments: document.Compact(document.New(pair("taskId", next.reply.Text("data.row.taskId")), pair("includeEvidence", true), pair("includeResult", true))),
		})
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := document.Decode(raw)
		answer := object(decoded).At("structuredContent")
		if err != nil || answer.Text("status") != "unavailable" || answer.Text("code") != "TASK_UNAVAILABLE" || answer.At("data") != nil || s.engine.ended {
			t.Fatal(string(raw), err)
		}
		return
	}
	t.Fatal("no recorded status")
}
