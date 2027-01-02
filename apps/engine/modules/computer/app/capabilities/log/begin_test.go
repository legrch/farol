package log

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestACallIsRecordedTwice(t *testing.T) {
	o := newOwner()
	j, _, _ := opened(t, o)
	end := j.Begin(clientport.LogCall{
		Source: "ChatGPT",
		Kind:   "computer_workspace_list",
		Target: clientport.JournalTarget{WorkspaceID: "w"},
	})
	end(ok())
	flushed := j.Flush(context.Background(), time.Minute)
	if flushed.Writer != j.writer || !flushed.OK || string(flushed.Diagnostics) != `{"unmappedCodes":0,"rejectedMetadata":0,"recentRejections":[],"writeFailures":0,"droppedEntries":0,"unrecordedUncertainEntries":0}` {
		t.Error(flushed.Writer, string(flushed.Diagnostics), flushed.OK)
	}
	var phases []string
	for _, body := range o.bodies(methodAppend) {
		if _, told := body.Member("diagnostics"); told || body.Text("writer") != j.writer {
			t.Errorf("%s", document.Compact(body))
		}
		for _, entry := range body.List("entries") {
			phases = append(phases, entry.(*document.Object).Text("event.lifecycle.id")+" "+entry.(*document.Object).Text("event.lifecycle.phase"))
		}
	}
	if strings.Join(phases, ",") != "id-2 started,id-2 observed" {
		t.Error(phases)
	}
}

// A call that cannot be recorded is counted and still served.
func TestACallWithoutAnIDIsCounted(t *testing.T) {
	o := newOwner()
	j, _, ids := opened(t, o)
	ids.err = errors.New("no randomness")
	j.Begin(clientport.LogCall{})(ok())
	flushed := j.Flush(context.Background(), time.Minute)
	if len(o.bodies(methodAppend)) == 0 || !strings.Contains(string(flushed.Diagnostics), `"droppedEntries":1,"unrecordedUncertainEntries":1`) {
		t.Errorf("%s", flushed.Diagnostics)
	}
	if _, err := New(j.deps).Open(context.Background(), clientport.LogOpenParams{
		Member:  o,
		Binding: bound,
	}); err == nil {
		t.Error("opened without a name")
	}
}

func decoded(t *testing.T, text string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(text))
	if err != nil {
		t.Fatal(text, err)
	}
	return value.(*document.Object)
}

func TestACommandIsRecordedByReference(t *testing.T) {
	l := lifecycle{
		id:      "id",
		binding: bound,
		began:   began,
		call: clientport.LogCall{
			Source: "ChatGPT",
			Kind:   "computer_shell_cancel",
			Target: clientport.JournalTarget{
				WorkspaceID:  "w",
				RelativePath: ".",
				Command:      "git",
			},
			OperationID: "cancel",
			SubjectID:   "start",
		},
	}
	const target = `"source":"ChatGPT","kind":"computer_shell_cancel","target":{"relativePath":".","command":"git"}`
	reference := func(id string) string {
		return `{"owner":"computer.process","operationId":"` + id + `","buildId":"build","runtimeId":"runtime","backendGeneration":"backend","binding":"requested"}`
	}
	execution := `"execution":{"operationRef":` + reference("cancel") + `,"subjectRef":` + reference("start") + `,"requestedAt":1700000000000}`
	want := `{"workspaceId":"w","event":{` + target + `,"at":1700000000000,"durationMs":0,"stated":{"outcome":"pending","code":null},"lifecycle":{"id":"id","phase":"started"},` + execution + `}}`
	if got := string(document.Compact(l.started())); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	want = `{"workspaceId":"w","event":{` + target + `,"at":1700000001500,"durationMs":1500,"answered":{"value":{"status":"ok"}},"lifecycle":{"id":"id","phase":"observed"},` + execution + `}}`
	if got := string(document.Compact(l.observed(ok(), began.Add(1500*time.Millisecond)))); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	l.call.OperationID = ""
	if got := string(document.Compact(l.started())); !strings.Contains(got, `"operationRef":null,"subjectRef":{`) {
		t.Error(got)
	}
	unstarted := decoded(t, `{"status":"refused","code":"`+capabilityport.CodeUnstarted+`"}`)
	if got := string(document.Compact(l.observed(unstarted, began))); !strings.Contains(got, `"stated":{"outcome":"refused","code":"`+capabilityport.CodeUnstarted+`"}`) {
		t.Error(got)
	}
	for reason, kept := range map[string]bool{
		"secret text": false,
		"":            false,
		"cwd_fence":   true,
	} {
		answer := decoded(t, `{"status":"refused","nativeRefusalReason":"`+reason+`"}`)
		if _, held := l.observed(answer, began).At("event").Member("reason"); held != kept {
			t.Errorf("reason %q: %v", reason, held)
		}
	}
}

func TestATargetNamesNoOtherCommand(t *testing.T) {
	for want, from := range map[string]clientport.JournalTarget{
		`{}`:                  {WorkspaceID: "w"},
		`{"command":"other"}`: {Command: "deploy-secret"},
		`{"handle":"unrecognized","start":"unknown"}`: {Unstarted: true},
	} {
		if got := string(document.Compact(target(from))); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	for id, want := range map[string]string{
		"w":                                    "w",
		"\xff":                                 "[unrepresentable]",
		strings.Repeat("a", identifierUnits+1): "[unrepresentable]",
		strings.Repeat("a", identifierUnits):   strings.Repeat("a", identifierUnits),
	} {
		if got := identified(id); got != want {
			t.Errorf("%.40q for %.40q", got, id)
		}
	}
}

func TestARefusedReadKeepsItsDiagnosis(t *testing.T) {
	binding := strings.Repeat("a", 64)
	for text, want := range map[string]int{
		`{"stage":"root","reason":"unsafe_root","diagnosticBinding":"` + binding + `"}`: 2,
		`{"stage":"root","reason":"unsafe_root","diagnosticBinding":"short"}`:           0,
		`{"stage":"root","reason":"secret","diagnosticBinding":"` + binding + `"}`:      0,
	} {
		if got := diagnosed(decoded(t, text)); len(got) != want {
			t.Errorf("%s: %v", text, got)
		}
	}
	if diagnosed(nil) != nil {
		t.Error("a diagnosis of nothing")
	}
}

// Only closed words, numbers and truths of an answer leave this process.
func TestTheClosedViewOfAnAnswer(t *testing.T) {
	for from, want := range map[string]string{
		`{"status":"ok","message":"secret","data":{"content":"secret","state":"running","exitCode":3,"rootWaited":true,"outputDrained":"yes"}}`: `{"data":{"state":"running","rootWaited":true,"outputDrained":false,"exitCode":3},"status":"ok"}`,
		`{"code":"secret","status":{"a":1},"state":404,"phase":null}`:                                                                           `{"code":"?","status":null,"state":404,"phase":null}`,
		`{"error":"secret","reason":null}`:                                              `{"reason":null,"error":"?"}`,
		`{"error":{"code":"EPIPE","message":"secret","name":"secret"}}`:                 `{"error":{"code":"EPIPE"}}`,
		`{"error":7,"name":"AbortError","ok":"secret"}`:                                 `{"error":{},"name":"AbortError"}`,
		`{"data":"secret","failure":["secret"],"evidence":{"operationId":"secret"}}`:    `{"evidence":{}}`,
		`{"evidence":{"operationId":"00000000-0000-4000-8000-000000000001"},"ok":true}`: `{"evidence":{"operationId":"00000000-0000-4000-8000-000000000001"},"ok":true}`,
		`{"data":{"exitCode":"secret","error":{"code":"secret"}}}`:                      `{"data":{"error":{"code":"?"},"exitCode":"?"}}`,
	} {
		if got := string(document.Compact(picked(decoded(t, from), answerFields()))); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", from, got, want)
		}
	}
}
