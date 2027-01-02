//go:build darwin || linux

package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
)

func TestAReadThatFailedSaysNothing(t *testing.T) {
	out, err := served(t, &asked{err: errDisk})["computer.member.observe"].Handle(ctx, envelope.Request{
		RequestID: "request",
		Body:      []byte("{}"),
	})
	if out != nil || !errors.Is(err, errDisk) {
		t.Fatal("a read that failed said something", out, err)
	}
}

// A member asks for its watch again and again, so it is often sent while a call
// that runs alone is under way. Over the connection's own wire the Stop answers
// it all the same, before that call has ended, and the call is answered after.
func TestAMemberHearsAStopOverItsWireUnderACallThatRunsAlone(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := p.connect(t)
	c.entered, c.held = make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(c.held) })
	server, err := desktopserver.New(desktopserver.Config{
		BuildID:    "build",
		ProfileID:  "profile",
		Generation: "core",
		Methods:    c.methods,
	})
	if err != nil {
		t.Fatal(err)
	}
	ours, theirs := net.Pipe()
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx, theirs, theirs) }()
	defer func() {
		// A test that failed under the held call lets the server end too.
		release()
		_ = ours.Close()
		select {
		case err := <-served:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("the server did not end")
		}
	}()
	if err := ours.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	sent := 0
	send := func(method, operation, body string, bound *wire.Context) string {
		t.Helper()
		sent++
		call := wire.Request{
			Jsonrpc: "2.0",
			Id:      "desktop-call:00000000-0000-4000-8000-000000000001:" + strconv.Itoa(sent),
			Method:  method,
			Params: wire.Call{
				Context: bound,
				Body:    json.RawMessage(body),
			},
		}
		if operation != "" {
			call.Params.OperationId = &operation
		}
		raw, err := json.Marshal(call)
		if err == nil {
			err = ipc.WriteFrame(ours, raw)
		}
		if err != nil {
			t.Fatal(method, err)
		}
		return call.Id
	}
	answered := func(id string) string {
		t.Helper()
		var got wire.Response
		raw, err := ipc.ReadFrame(ours)
		if err == nil {
			err = json.Unmarshal(raw, &got)
		}
		if err != nil || got.Result == nil || got.Result.RequestId != id {
			t.Fatalf("the answer of %s: %v %s", id, err, raw)
		}
		code := ""
		if got.Result.Code != nil {
			code = *got.Result.Code
		}
		return strings.TrimSpace(got.Result.Status + " " + code + " " + string(got.Result.Data))
	}
	bound := &wire.Context{
		ProfileId:         "profile",
		BackendGeneration: "core",
	}
	answered(send("core.handshake", "", fmt.Sprintf(`{"protocolMajor":%d,"protocolMinor":%d,"buildId":"build","profileId":"profile"}`, wire.ProtocolMajor, wire.ProtocolMinor), nil))
	expect(t, answered(send("computer.member.join", "", `{"digest":"`+a+`"}`, bound)), "ok  {}")
	write := send("computer.workspace.write", "operation-write", `{}`, bound)
	select {
	case <-c.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the write did not begin")
	}
	watch := send("computer.member.observe", "", `{}`, bound)
	p.stop(t)
	expect(t, answered(watch), `ok  {"stopping":true}`)
	release()
	expect(t, answered(write), "unknown COMPUTER_MCP_STOPPING")
	expect(t, answered(send("computer.member.leave", "", `{"effectsUnresolved":true}`, bound)), "ok  {}")
	if err := p.confirm(); err != nil {
		t.Fatal(err)
	}
}

// A waiting read is bounded, and a Stop of this or another owner answers it.
func TestAWaitingReadAnswersAStop(t *testing.T) {
	read := func(c *connection, within context.Context) <-chan string {
		answered := make(chan string, 1)
		go func() {
			out, err := c.methods["computer.member.observe"].Handle(within, envelope.Request{
				RequestID: "request",
				Body:      []byte("{}"),
			})
			if err != nil {
				t.Error(err)
				answered <- ""
				return
			}
			answered <- strings.TrimSpace(out.Status + " " + out.Code + " " + string(out.Data))
		}()
		return answered
	}
	member := func(wait time.Duration) (*product, *connection) {
		t.Helper()
		p := compose(t)
		p.prepare(t, a)
		c := over(t, owners{
			lifetime: p.lifetime,
			fence:    p.fence,
			patience: wait,
		})
		expect(t, c.join(t, a), "ok")
		return p, c
	}
	_, brief := member(10 * time.Millisecond)
	expect(t, <-read(brief, ctx), `ok  {"stopping":false}`)

	// Longer than this test may run: only the Stop can answer.
	p, patient := member(time.Hour)
	waiting := read(patient, ctx)
	time.Sleep(50 * time.Millisecond)
	p.stop(t)
	expect(t, <-waiting, `ok  {"stopping":true}`)
	expect(t, <-read(patient, ctx), `ok  {"stopping":true}`)

	p, patient = member(time.Hour)
	repo, err := lifecyclerepo.New(p.root)
	if err != nil {
		t.Fatal(err)
	}
	other := &product{root: p.root}
	if other.lifetime, err = lifecyclecap.New(repo, p.fence); err != nil {
		t.Fatal(err)
	}
	waiting = read(patient, ctx)
	other.stop(t)
	expect(t, <-waiting, `ok  {"stopping":true}`)

	_, patient = member(time.Hour)
	abandoned, cancel := context.WithCancel(ctx)
	cancel()
	if got := <-read(patient, abandoned); !strings.HasPrefix(got, "refused ") {
		t.Fatal("an abandoned read said there is no Stop", got)
	}
}
