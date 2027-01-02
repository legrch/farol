//go:build darwin || linux

package connector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/ipc"
)

var secret = strings.Repeat("5ec7e7", 10) + "abcd"

var peerBinding = wire.ComputerConnectorBinding{
	BuildId:             "build",
	ProfileId:           "profile",
	BackendGeneration:   "backend",
	RuntimeId:           "runtime",
	ConnectorGeneration: "1",
}

// peer is the engine side as a script says it.
type peer struct {
	t    *testing.T
	conn net.Conn
}

func listen(t *testing.T) (net.Listener, connector.Endpoint) {
	t.Helper()
	path := filepath.Join(private(t, connectorParent, "farol-mcp-test-"), socketName)
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener, connector.Endpoint{
		SocketPath: path,
		Token:      secret,
		Binding: identity.Binding{
			BuildID:             "build",
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: "1",
		},
	}
}

func accept(t *testing.T, listener net.Listener) *peer {
	conn, err := listener.Accept()
	if err != nil {
		return nil
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &peer{
		t:    t,
		conn: conn,
	}
}

func (p *peer) read() []byte {
	data, err := ipc.ReadFrame(p.conn)
	if err != nil {
		p.t.Error("peer read", err)
	}
	return data
}

// request reads one request as the real server would parse it.
func (p *peer) request() wire.Request {
	var request wire.Request
	data := p.read()
	if wire.Validate("Request", data) != nil || json.Unmarshal(data, &request) != nil {
		p.t.Error("peer got an invalid request")
	}
	return request
}

func (p *peer) send(data []byte) {
	if err := ipc.WriteFrame(p.conn, data); err != nil {
		p.t.Error("peer write", err)
	}
}

func answerOf(request wire.Request, status, code string, data string) wire.Response {
	result := &wire.Outcome{
		Status:      status,
		RequestId:   request.Id,
		OperationId: request.Params.OperationId,
		Context: wire.Context{
			ProfileId:         "profile",
			BackendGeneration: "backend",
		},
	}
	if code != "" {
		result.Code = &code
	}
	if data != "" {
		result.Data = []byte(data)
	}
	return wire.Response{
		Jsonrpc: "2.0",
		Id:      &request.Id,
		Result:  result,
	}
}

func (p *peer) reply(request wire.Request, status, code, data string) {
	p.send(encoded(p.t, answerOf(request, status, code, data)))
}

func identityOf() wire.Identity {
	return wire.Identity{
		ProtocolMajor:     wire.ProtocolMajor,
		ProtocolMinor:     wire.ProtocolMinor,
		BuildId:           "build",
		ProfileId:         "profile",
		BackendGeneration: "backend",
		Capabilities:      []string{"core.status"},
		MaxFrameBytes:     ipc.MaxFrameBytes,
	}
}

// greet plays a sound greeting and handshake.
func (p *peer) greet() {
	p.read()
	p.send(encoded(p.t, peerBinding))
	request := p.request()
	p.reply(request, "ok", "", string(encoded(p.t, identityOf())))
}

// gone requires that the member closed its descriptor.
func (p *peer) gone() {
	if _, err := io.Copy(io.Discard, p.conn); err != nil && !strings.Contains(err.Error(), "reset") {
		p.t.Error("peer drain", err)
	}
}

func joined(t *testing.T) (clientport.Member, *peer) {
	t.Helper()
	listener, endpoint := listen(t)
	accepted := make(chan *peer, 1)
	go func() {
		p := accept(t, listener)
		if p != nil {
			p.greet()
		}
		accepted <- p
	}()
	member, err := Entry{Timers: clock.System{}}.Open(bounded(t), endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = member.Close() })
	return member, <-accepted
}

func TestOpenGreetsAndShakesHandsOnce(t *testing.T) {
	listener, endpoint := listen(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		p := accept(t, listener)
		var hello wire.ComputerConnectorHello
		data := p.read()
		if len(data) > maxHello || wire.Validate("ComputerConnectorHello", data) != nil || json.Unmarshal(data, &hello) != nil ||
			hello.Token != secret || hello.Binding != peerBinding {
			t.Error("hello")
		}
		p.send(encoded(t, peerBinding))
		request := p.request()
		if request.Method != "core.handshake" || request.Params.Context != nil ||
			!regexp.MustCompile(`^desktop-call:[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}:1$`).MatchString(request.Id) {
			t.Error("handshake request", request.Method, request.Id)
		}
		p.reply(request, "ok", "", string(encoded(t, identityOf())))
		p.gone()
	}()
	member, err := Entry{Timers: clock.System{}}.Open(bounded(t), endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if got := member.Capabilities(); len(got) != 1 || got[0] != "core.status" {
		t.Fatal(got)
	}
	if err := member.Close(); err != nil {
		t.Fatal(err)
	}
	<-done
}

func TestOpenRefusesAWrongPeer(t *testing.T) {
	other := peerBinding
	other.RuntimeId = "other"
	handshake := func(change func(*wire.Response)) func(*peer) {
		return func(p *peer) {
			p.read()
			p.send(encoded(p.t, peerBinding))
			request := p.request()
			response := answerOf(request, "ok", "", string(encoded(p.t, identityOf())))
			change(&response)
			p.send(encoded(p.t, response))
		}
	}
	named := func(change func(*wire.Identity)) func(*wire.Response) {
		return func(r *wire.Response) {
			changed := identityOf()
			change(&changed)
			r.Result.Data = encoded(t, changed)
		}
	}
	wrong := "desktop-call:wrong:1"
	for name, c := range map[string]struct {
		script func(*peer)
		kind   failure.Kind
	}{
		"silent refusal":  {func(p *peer) { p.read(); _ = p.conn.Close() }, failure.Unavailable},
		"crossed ack":     {func(p *peer) { p.read(); p.send(encoded(p.t, other)) }, failure.Refused},
		"malformed ack":   {func(p *peer) { p.read(); p.send([]byte(`{`)) }, failure.Refused},
		"oversized ack":   {func(p *peer) { p.read(); _, _ = p.conn.Write([]byte{0, 0x20, 0, 0}) }, failure.Unavailable},
		"no identity":     {func(p *peer) { p.read(); p.send(encoded(p.t, peerBinding)); p.read() }, failure.Unavailable},
		"wrong id":        {handshake(func(r *wire.Response) { r.Id = &wrong }), failure.Refused},
		"wrong context":   {handshake(func(r *wire.Response) { r.Result.Context.BackendGeneration = "old" }), failure.Refused},
		"wrong build":     {handshake(named(func(i *wire.Identity) { i.BuildId = "other" })), failure.Refused},
		"wrong protocol":  {handshake(named(func(i *wire.Identity) { i.ProtocolMajor++ })), failure.Refused},
		"wrong frame":     {handshake(named(func(i *wire.Identity) { i.MaxFrameBytes-- })), failure.Refused},
		"refused outcome": {handshake(func(r *wire.Response) { r.Result.Status = "refused" }), failure.Refused},
		"fault": {handshake(func(r *wire.Response) {
			r.Result, r.Error = nil, &wire.Fault{
				Code:    -32003,
				Message: secret,
			}
		}), failure.Refused},
	} {
		t.Run(name, func(t *testing.T) {
			listener, endpoint := listen(t)
			done := make(chan struct{})
			go func() {
				defer close(done)
				p := accept(t, listener)
				c.script(p)
				if name != "silent refusal" {
					_ = p.conn.(*net.UnixConn).CloseWrite()
					p.gone()
				}
			}()
			member, err := Entry{Timers: clock.System{}}.Open(bounded(t), endpoint)
			if member != nil {
				t.Fatal("opened")
			}
			kind(t, err, c.kind, secret)
			<-done
		})
	}
}

func TestOpenRefusesBeforeItConnects(t *testing.T) {
	_, endpoint := listen(t)
	over, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Entry{Timers: clock.System{}}.Open(over, endpoint)
	kind(t, err, failure.Refused, secret)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*connector.Endpoint){
		"token":    func(e *connector.Endpoint) { e.Token = "short" },
		"relative": func(e *connector.Endpoint) { e.SocketPath = "computer.sock" },
		"nul":      func(e *connector.Endpoint) { e.SocketPath = "/a\x00" },
		"binding":  func(e *connector.Endpoint) { e.Binding.ProfileID = "" },
	} {
		changed := endpoint
		change(&changed)
		_, err := Entry{Timers: clock.System{}}.Open(bounded(t), changed)
		if err == nil {
			t.Fatal("accepted", name)
		}
		kind(t, err, failure.Refused, secret)
	}
	missing := endpoint
	missing.SocketPath += "x"
	_, err = Entry{Timers: clock.System{}}.Open(bounded(t), missing)
	kind(t, err, failure.Unavailable, secret)
}

// A context that ends while the listener is silent ends the attempt.
func TestOpenEndsWithItsContext(t *testing.T) {
	listener, endpoint := listen(t)
	ctx, cancel := context.WithCancel(bounded(t))
	done := make(chan struct{})
	go func() {
		defer close(done)
		p := accept(t, listener)
		p.read()
		cancel()
		p.gone()
	}()
	_, err := Entry{Timers: clock.System{}}.Open(ctx, endpoint)
	kind(t, err, failure.Unavailable, secret)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-done
}
