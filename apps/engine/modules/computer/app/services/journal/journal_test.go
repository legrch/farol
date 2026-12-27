package journal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/pkg/fake"
)

// owner is the engine's log. It answers each request with the next scripted
// answer of its method, or as a log that keeps everything.
type owner struct {
	client.Member
	mu       sync.Mutex
	scripted map[string][]reply
	asked    map[string][]*document.Object
	contexts []context.Context
	arrived  chan string
	done     chan struct{}
}

type reply struct {
	status, code, data string
	err                error
	hold               chan struct{}
}

func newOwner() *owner {
	return &owner{scripted: map[string][]reply{}, asked: map[string][]*document.Object{}, arrived: make(chan string, 4096), done: make(chan struct{})}
}

func (o *owner) Done() <-chan struct{} { return o.done }

func (o *owner) Call(ctx context.Context, call client.MemberCall) (client.MemberAnswer, error) {
	value, _ := document.Decode(call.Body)
	next := reply{status: "ok", data: map[string]string{
		methodLabels: `{"workspaces":[{"id":"w","label":"Mine"},{"id":"w","label":"Second"}]}`,
		methodAppend: kept(value), methodFlush: `{"saved":true,"drained":true}`}[call.Method]}
	o.mu.Lock()
	o.contexts = append(o.contexts, ctx)
	o.asked[call.Method] = append(o.asked[call.Method], value.(*document.Object))
	if script := o.scripted[call.Method]; len(script) > 0 {
		next, o.scripted[call.Method] = script[0], script[1:]
	}
	o.mu.Unlock()
	o.arrived <- call.Method
	if next.hold != nil {
		select {
		case <-next.hold:
		case <-ctx.Done():
			return client.MemberAnswer{}, failure.Wrap(failure.Unknown, "gave_up", ctx.Err())
		}
	}
	return client.MemberAnswer{Status: next.status, Code: next.code, Data: []byte(next.data)}, next.err
}

func (o *owner) bodies(method string) []*document.Object {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]*document.Object(nil), o.asked[method]...)
}

// kept is the answer of a log that keeps a whole batch.
func kept(body any) string {
	batch, _ := body.(*document.Object)
	if batch == nil {
		return ""
	}
	words := make([]string, len(batch.List("entries")))
	for i := range words {
		words[i] = `"kept"`
	}
	return `{"entries":[` + strings.Join(words, ",") + `],"saved":true}`
}

type names struct {
	mu   sync.Mutex
	next int
	err  error
}

func (n *names) NewID() (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.next++
	return fmt.Sprintf("id-%d", n.next), n.err
}

var began = time.UnixMilli(1700000000000)

var bound = connector.Binding{BuildID: "build", RuntimeID: "runtime", BackendGeneration: "backend"}

func opened(t *testing.T, o *owner) (*Journal, *fake.Timers, *names) {
	t.Helper()
	timers, ids := &fake.Timers{}, &names{}
	entry := NewEntry(Dependencies{IDs: ids, Timers: timers, Clock: fake.Clock{At: began}, WithTimeout: context.WithTimeout})
	j, err := entry.Open(context.Background(), o, bound)
	if err != nil {
		t.Fatal(err)
	}
	return j.(*Journal), timers, ids
}

func ok() *document.Object { return document.New(pair("status", "ok")) }

func TestAJournalKnowsTheNamesOfTheWorkspaces(t *testing.T) {
	o := newOwner()
	o.scripted[methodLabels] = []reply{
		{status: "ok", data: `{"workspaces":[{"id":"w","label":"Old"}]}`}, {status: "refused", code: "no"}, {status: "ok", data: `{"workspaces":[]}`},
	}
	j, _, _ := opened(t, o)
	if j.writer != "1700000000000-id-1" {
		t.Error(j.writer)
	}
	// A log that does not answer leaves the last names, one without the
	// workspace does not.
	for _, want := range []string{"Old", "", "Mine"} {
		if got := j.Label(context.Background(), "w"); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// A context that ends while its frame is written ends the whole connection, so
// no deadline of the log may reach the connector.
func TestAnImpatientCallerLeavesTheRequestToItsOwnEnd(t *testing.T) {
	o := newOwner()
	j, _, _ := opened(t, o)
	ended := make(chan struct{})
	defer close(ended)
	o.scripted[methodLabels] = []reply{{hold: ended}}
	o.scripted[methodFlush] = []reply{{hold: ended}}
	if got := j.Label(context.Background(), "w"); got != "Mine" {
		t.Errorf("%q", got)
	}
	if _, _, ok := j.Flush(context.Background(), 20*time.Millisecond); ok {
		t.Error("a log that did not answer was flushed")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.contexts) != 3 {
		t.Fatal(len(o.contexts))
	}
	for _, ctx := range o.contexts {
		if _, bounded := ctx.Deadline(); bounded || ctx.Err() != nil {
			t.Error("the request ends with its caller")
		}
	}
}

func TestAnOldAnswerAboutNamesIsNotKept(t *testing.T) {
	o := newOwner()
	j, _, _ := opened(t, o)
	<-o.arrived
	slow := reply{status: "ok", data: `{"workspaces":[{"id":"w","label":"Old"}]}`, hold: make(chan struct{})}
	o.scripted[methodLabels] = []reply{slow}
	j.deps.WithTimeout = func(ctx context.Context, _ time.Duration) (context.Context, context.CancelFunc) {
		return context.WithCancel(ctx)
	}
	got := make(chan string, 1)
	go func() { got <- j.Label(context.Background(), "w") }()
	<-o.arrived
	if name := j.Label(context.Background(), "w"); name != "Mine" {
		t.Fatal(name)
	}
	close(slow.hold)
	if name := <-got; name != "Mine" {
		t.Error("an older answer replaced a newer one:", name)
	}
}

func TestACallIsRecordedTwice(t *testing.T) {
	o := newOwner()
	j, _, _ := opened(t, o)
	end := j.Begin(client.JournalCall{Source: "ChatGPT", Kind: "computer_workspace_list", Target: client.JournalTarget{WorkspaceID: "w"}})
	end(ok())
	writer, counts, stored := j.Flush(context.Background(), time.Minute)
	if writer != j.writer || !stored || string(counts) != `{"unmappedCodes":0,"rejectedMetadata":0,"recentRejections":[],"writeFailures":0,"droppedEntries":0,"unrecordedUncertainEntries":0}` {
		t.Error(writer, string(counts), stored)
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
	j.Begin(client.JournalCall{})(ok())
	_, counts, _ := j.Flush(context.Background(), time.Minute)
	if len(o.bodies(methodAppend)) == 0 || !strings.Contains(string(counts), `"droppedEntries":1,"unrecordedUncertainEntries":1`) {
		t.Errorf("%s", counts)
	}
	if _, err := NewEntry(j.deps).Open(context.Background(), o, bound); err == nil {
		t.Error("opened without a name")
	}
}
