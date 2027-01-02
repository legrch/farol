package audit

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
)

// blocked is a log whose writes wait until released.
type blocked struct {
	*memory
	entered chan struct{}
	release chan struct{}
}

func (b blocked) AppendEntries(entries []audit.Entry) error {
	b.entered <- struct{}{}
	<-b.release
	return b.memory.AppendEntries(entries)
}

// pipe is one served client, as the host and a connector socket both are.
type pipe struct {
	t    *testing.T
	in   *io.PipeWriter
	out  chan wire.Response
	sent int
	wire *wire.Context
}

func served(t *testing.T, methods map[string]envelope.Method) *pipe {
	t.Helper()
	methods["computer.workspace.list"] = envelope.Method{Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{
			Status: "ok",
			Data:   json.RawMessage(`{}`),
		}, nil
	}}
	server, err := desktopserver.New(desktopserver.Config{
		BuildID:    "build",
		ProfileID:  "profile",
		Generation: "backend",
		Methods:    methods,
	})
	if err != nil {
		t.Fatal(err)
	}
	in, client := io.Pipe()
	answers, out := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background(), in, out) }()
	p := &pipe{
		t:   t,
		in:  client,
		out: make(chan wire.Response, 8),
	}
	go func() {
		defer close(p.out)
		for {
			raw, err := ipc.ReadFrame(answers)
			if err != nil {
				return
			}
			var response wire.Response
			if json.Unmarshal(raw, &response) == nil {
				p.out <- response
			}
		}
	}()
	t.Cleanup(func() {
		_ = client.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	p.send("core.handshake", wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       "build",
		ProfileId:     "profile",
	})
	hello := p.next()
	p.wire = &hello.Result.Context
	return p
}

func (p *pipe) send(method string, body any) string {
	p.t.Helper()
	p.sent++
	id := "desktop-call:11111111-1111-4111-8111-111111111111:" + strconv.Itoa(p.sent)
	params := map[string]any{"body": body}
	if p.wire != nil {
		params["context"] = *p.wire
	}
	raw, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		p.t.Fatal(err)
	}
	if err := ipc.WriteFrame(p.in, raw); err != nil {
		p.t.Fatal(err)
	}
	return id
}

func (p *pipe) next() wire.Response {
	p.t.Helper()
	select {
	case response, open := <-p.out:
		if !open || response.Result == nil {
			p.t.Fatalf("the pipe ended or refused: %+v", response)
		}
		return response
	case <-time.After(5 * time.Second):
		p.t.Fatal("no answer")
		return wire.Response{}
	}
}

// answers expects the next frame to be the answer of id.
func (p *pipe) answers(id, status, code string) {
	p.t.Helper()
	response := p.next()
	got := ""
	if response.Result.Code != nil {
		got = *response.Result.Code
	}
	if *response.Id != id || response.Result.Status != status || got != code {
		p.t.Fatal(*response.Id, id, response.Result.Status, got)
	}
}

// joined waits for the work of the answers given up: a call that is refused
// alone begins again once none is late.
func joined(t *testing.T, log opened) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if status, _, _ := call(t, log.Host(), "operation.log.flush", `{"writer":"`+writer+`"}`); status == "ok" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the late work never ended")
		}
	}
}

func TestAStalledLogAnswersUnknownAndNeverEndsThePipe(t *testing.T) {
	batch := json.RawMessage(`{"writer":"` + writer + `","entries":[{"event":` + strings.Replace(entry, "You", "ChatGPT", 1) + `}]}`)
	for side, methods := range map[string]func(opened) map[string]envelope.Method{
		"host":   func(l opened) map[string]envelope.Method { return l.Host() },
		"socket": func(l opened) map[string]envelope.Method { return l.SocketFor(identity.ChatGPT, nil) },
	} {
		t.Run(side, func(t *testing.T) {
			store := blocked{
				memory:  &memory{},
				entered: make(chan struct{}, 4),
				release: make(chan struct{}),
			}
			log := openedWith(t, composed(store))
			log.bound(50 * time.Millisecond)
			client := served(t, methods(log))
			first := client.send("operation.log.append", batch)
			<-store.entered
			// A call beside it is answered while the write is stuck.
			client.answers(client.send("computer.workspace.list", map[string]any{}), "ok", "")
			client.answers(first, "unknown", "OPERATION_LOG_STALLED")
			// Nothing more waits on the stuck log: a later call is not run, and
			// says so as a full pipe does, which a writer takes again.
			client.answers(client.send("operation.log.append", batch), "unavailable", "handler_backpressure")
			client.answers(client.send("operation.log.flush", json.RawMessage(`{"writer":"`+writer+`"}`)), "unavailable", "handler_backpressure")
			if len(store.entered) != 0 {
				t.Fatal("a second write was begun")
			}
			close(store.release)
			// The late end answers nobody: the next frame is the next call's.
			joined(t, log)
			client.answers(client.send("computer.workspace.list", map[string]any{}), "ok", "")
			client.answers(client.send("operation.log.append", batch), "ok", "")
			store.memory.mu.Lock()
			defer store.memory.mu.Unlock()
			if len(store.memory.entries) != 2 {
				t.Fatal(len(store.memory.entries))
			}
		})
	}
}

// One batch has one counter. Its sender counts a batch whose answer was given
// up, so the log counts no loss of it when the write fails after that, only the
// code it has no place for, which the sender cannot see.
func TestABatchGivenUpIsCountedByItsSenderAlone(t *testing.T) {
	unfit := `{"at":1790000000000,"source":"You","kind":"not.a.kind","target":{},"durationMs":1,"stated":{"outcome":"done","code":null}}`
	uncertain := `{"at":1790000000000,"source":"You","kind":"general.update","target":{},"durationMs":1,"stated":{"outcome":"unknown","code":"NOT_A_CODE_OF_THE_LOG"}}`
	batch := json.RawMessage(`{"writer":"` + writer + `","entries":[{"event":` + uncertain + `},{"event":` + unfit + `}]}`)
	store := blocked{
		memory:  &memory{fail: true},
		entered: make(chan struct{}, 4),
		release: make(chan struct{}),
	}
	log := openedWith(t, composed(store))
	log.bound(50 * time.Millisecond)
	client := served(t, log.Host())
	first := client.send("operation.log.append", batch)
	<-store.entered
	client.answers(first, "unknown", stalled)
	close(store.release)
	joined(t, log)
	// An answer that was delivered leaves the counting with the log.
	want := audit.Counters{UnmappedCodes: 1}
	for _, delivered := range []bool{false, true} {
		if delivered {
			log.bound(time.Minute)
			client.answers(client.send("operation.log.append", batch), "ok", "")
			want = audit.Counters{
				UnmappedCodes:              2,
				RejectedMetadata:           1,
				WriteFailures:              1,
				DroppedEntries:             2,
				UnrecordedUncertainEntries: 1,
				RecentRejections: []audit.Rejection{{
					Kind: "unparsed",
					Issues: []audit.Issue{{
						Path: "(root)",
						Code: "custom",
					}},
				}},
			}
		}
		// The count is on disk with the next turn; a second one begins only after it.
		log.ticks <- time.Now()
		log.ticks <- time.Now()
		store.memory.mu.Lock()
		got := store.counted
		store.memory.mu.Unlock()
		if string(fields.Marshal(audit.Saved(got))) != string(fields.Marshal(audit.Saved(want))) {
			t.Errorf("%v: %s", delivered, fields.Marshal(audit.Saved(got)))
		}
	}
}

// reading is a log whose first read waits until released.
type reading struct {
	*memory
	entered chan struct{}
	release chan struct{}
}

func (r reading) ReadEntries(p repoport.ReadEntriesParams) audit.Read {
	r.entered <- struct{}{}
	<-r.release
	return r.memory.ReadEntries(p)
}

func TestALookupGivenUpAsksNoMoreAndIsJoinedByTheClose(t *testing.T) {
	for name, abandon := range map[string]func(opened, context.CancelFunc){
		"its caller leaves": func(_ opened, cancel context.CancelFunc) { cancel() },
		"its bound passes":  func(log opened, _ context.CancelFunc) { log.bound(10 * time.Millisecond) },
	} {
		t.Run(name, func(t *testing.T) {
			store := reading{
				memory:  &memory{},
				entered: make(chan struct{}, 1),
				release: make(chan struct{}),
			}
			log := openedWith(t, composed(store))
			var asked atomic.Int32
			granting := func(context.Context, *computerv1.ReadRequest) string {
				asked.Add(1)
				return strings.Repeat("a", 64)
			}
			call(t, log.Host(), "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Project"}]}`)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if name == "its bound passes" {
				abandon(log, cancel)
			}
			answered := make(chan *envelope.Outcome, 1)
			lookup := log.SocketFor(identity.ChatGPT, granting)["operation.log.lookup"]
			go func() {
				out, _ := lookup.Handle(ctx, envelope.Request{
					RequestID: "r",
					Body:      []byte(lookupBody),
				})
				answered <- out
			}()
			// Between the two authorizations.
			<-store.entered
			if name == "its caller leaves" {
				abandon(log, cancel)
			}
			if out := <-answered; out.Status != "unknown" || out.Code != stalled {
				t.Fatal(out.Status, out.Code)
			}
			closed := make(chan struct{})
			go func() { log.Close(); close(closed) }()
			select {
			case <-closed:
				t.Fatal("closed over work still under way")
			case <-time.After(50 * time.Millisecond):
			}
			close(store.release)
			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				t.Fatal("never closed")
			}
			if asked.Load() != 1 {
				t.Fatal("authorized after it ended", asked.Load())
			}
			// A closed log begins nothing.
			status, code, _ := call(t, log.SocketFor(identity.ChatGPT, granting), "operation.log.lookup", lookupBody)
			if status != "unavailable" || code != "handler_backpressure" || asked.Load() != 1 {
				t.Fatal(status, code, asked.Load())
			}
		})
	}
}

func TestACloseOverAStuckWriteIsBounded(t *testing.T) {
	store := blocked{
		memory:  &memory{},
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	defer close(store.release)
	log := openedWith(t, composed(store))
	log.bound(10 * time.Millisecond)
	if status, code, _ := call(t, log.Host(), "operation.log.append", `{"writer":"`+writer+`","entries":[{"event":`+entry+`}]}`); status != "unknown" || code != stalled {
		t.Fatal(status, code)
	}
	began := time.Now()
	log.Close()
	if waited := time.Since(began); waited < 500*time.Millisecond || waited > 1500*time.Millisecond {
		t.Fatal(waited)
	}
}

func TestAWorkspaceRemovedDuringAStalledWriteIsNotNamedAfterIt(t *testing.T) {
	store := blocked{
		memory:  &memory{},
		entered: make(chan struct{}, 4),
		release: make(chan struct{}),
	}
	log := openedWith(t, composed(store))
	log.bound(10 * time.Millisecond)
	host := log.Host()
	call(t, host, "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Docs"}]}`)
	row := `{"writer":"` + writer + `","entries":[{"workspaceId":"ws","event":{"at":1790000000000,"source":"You","kind":"general.update","target":{"relativePath":"private.md"},"durationMs":1,"stated":{"outcome":"done","code":null}}}]}`
	if status, _, _ := call(t, host, "operation.log.append", row); status != "unknown" {
		t.Fatal(status)
	}
	// The removal is not run while the log is stalled, so its teller keeps it.
	if status, code, _ := call(t, host, "operation.log.labels", `{"workspaces":[]}`); status != "unavailable" || code != "handler_backpressure" {
		t.Fatal(status, code)
	}
	close(store.release)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		status, _, _ := call(t, host, "operation.log.labels", `{"workspaces":[]}`)
		if status == "ok" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never accepted")
		}
	}
	log.bound(time.Minute)
	if status, code, _ := call(t, host, "operation.log.append", row); status != "ok" {
		t.Fatal(status, code)
	}
	store.memory.mu.Lock()
	defer store.memory.mu.Unlock()
	target := store.entries[len(store.entries)-1].Target
	if target.WorkspaceIdentity != nil || target.RelativePath != nil || target.Workspace == nil || *target.Workspace == "Docs" {
		t.Fatalf("%+v", target)
	}
}
