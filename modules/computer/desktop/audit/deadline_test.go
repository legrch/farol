package audit

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// blocked is a log whose writes wait until released.
type blocked struct {
	*memory
	entered chan struct{}
	release chan struct{}
}

func (b blocked) Append(entries []audit.Entry) error {
	b.entered <- struct{}{}
	<-b.release
	return b.memory.Append(entries)
}

// pipe is one served client, as the host and a connector socket both are.
type pipe struct {
	t    *testing.T
	in   *io.PipeWriter
	out  chan wire.Response
	sent int
	wire *wire.Context
}

func served(t *testing.T, methods map[string]desktop.Method) *pipe {
	t.Helper()
	methods["computer.workspace.list"] = desktop.Method{Handle: func(context.Context, desktop.Request) (*desktop.Outcome, error) {
		return &desktop.Outcome{Status: "ok", Data: json.RawMessage(`{}`)}, nil
	}}
	server, err := desktop.New(desktop.Config{BuildID: "build", ProfileID: "profile", Generation: "backend", Methods: methods})
	if err != nil {
		t.Fatal(err)
	}
	in, client := io.Pipe()
	answers, out := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background(), in, out) }()
	p := &pipe{t: t, in: client, out: make(chan wire.Response, 8)}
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
	p.send("core.handshake", wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: "build", ProfileId: "profile"})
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
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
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

func TestAStalledLogAnswersUnknownAndNeverEndsThePipe(t *testing.T) {
	batch := json.RawMessage(`{"writer":"` + writer + `","entries":[{"entry":` + entry + `}]}`)
	for side, methods := range map[string]func(Log) map[string]desktop.Method{
		"host":   Log.Host,
		"socket": func(l Log) map[string]desktop.Method { return l.Socket(desktop.Method{}) },
	} {
		t.Run(side, func(t *testing.T) {
			store := blocked{memory: &memory{}, entered: make(chan struct{}, 4), release: make(chan struct{})}
			log := New(composed(store), nil)
			log.calls.bound = 50 * time.Millisecond
			client := served(t, methods(log))
			first := client.send("operation.log.append", batch)
			<-store.entered
			// A call beside it is answered while the write is stuck.
			client.answers(client.send("computer.workspace.list", map[string]any{}), "ok", "")
			client.answers(first, "unknown", "OPERATION_LOG_STALLED")
			// Nothing more waits on the stuck log.
			client.answers(client.send("operation.log.append", batch), "unknown", "OPERATION_LOG_STALLED")
			client.answers(client.send("operation.log.flush", json.RawMessage(`{"writer":"`+writer+`"}`)), "unknown", "OPERATION_LOG_STALLED")
			if len(store.entered) != 0 {
				t.Fatal("a second write was begun")
			}
			closed := time.Now()
			log.Close()
			if time.Since(closed) > time.Second {
				t.Fatal("close waited for the stuck write")
			}
			close(store.release)
			// The late end answers nobody: the next frame is the next call's.
			for deadline := time.Now().Add(5 * time.Second); ; {
				log.calls.mu.Lock()
				late := log.calls.late
				log.calls.mu.Unlock()
				if late == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the late work never ended")
				}
				time.Sleep(time.Millisecond)
			}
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

func TestAnAbandonedRequestIsAnsweredWithoutItsWork(t *testing.T) {
	bounded := &calls{bound: time.Hour}
	release := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	outcome, err := bounded.within(ctx, func(inner context.Context) (*desktop.Outcome, error) {
		<-release
		return &desktop.Outcome{Status: "ok"}, inner.Err()
	})
	close(release)
	if err != nil || outcome.Code != "OPERATION_LOG_STALLED" {
		t.Fatal(outcome, err)
	}
}
