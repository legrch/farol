//go:build darwin || linux

package computer_test

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// engine is the scripted peer: the socket protocol of the core, a member that
// is always admitted, and two methods that do what the text of a call says.
type engine struct {
	t        *testing.T
	run      *run
	conn     net.Conn
	write    sync.Mutex
	held     chan struct{}
	stopped  chan struct{}
	asked    []string
	left     []string
	busy     int // leaves still to refuse
	unjoined bool
	joining  int
	// done is closed when the connection has ended or the scene cleans up:
	// nothing of the engine waits beyond it. work counts its goroutines.
	done  chan struct{}
	ended sync.Once
	work  sync.WaitGroup
}

// end closes the connection and frees whatever waits for the script.
func (e *engine) end() {
	e.ended.Do(func() {
		close(e.done)
		if e.conn != nil {
			_ = e.conn.Close()
		}
	})
}

func (e *engine) spawn(run func()) {
	e.work.Add(1)
	go func() {
		defer e.work.Done()
		run()
	}()
}

var (
	peerBinding = wire.ComputerConnectorBinding{
		BuildId:             "build",
		ProfileId:           "profile",
		BackendGeneration:   "backend",
		RuntimeId:           "runtime",
		ConnectorGeneration: "1",
	}
	peerToken = strings.Repeat("5ec7e7", 10) + "abcd"
)

func encode(t *testing.T, value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		t.Error(err)
	}
	return data
}

// publish makes a launch root with its socket and its launch file.
func publish(t *testing.T) (net.Listener, string) {
	t.Helper()
	parent := "/private/tmp"
	if runtime.GOOS == "linux" {
		parent = "/tmp"
	}
	root, err := os.MkdirTemp(parent, "farol-mcp-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "computer.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	file := filepath.Join(root, "computer-go-launch.json")
	data := encode(t, map[string]any{
		"schema":        "farol-go-connector/1",
		"lifecycleRoot": root,
		"opened": wire.ComputerConnectorOpened{
			AdmissionOperationId: "admission",
			Commands:             "workspace",
			Endpoint: wire.ComputerConnectorEndpoint{
				Binding:    peerBinding,
				SocketPath: socket,
				Token:      peerToken,
			},
			Execution: wire.ComputerConnectorExecution{
				OwnerId:       "owner",
				SessionId:     "session",
				TaskId:        "task",
				TaskEpoch:     "1",
				ParticipantId: "participant",
				TurnId:        "turn",
				Generation:    "1",
			},
		},
	})
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	// Reject a stale fixture before waiting for a connection the server cannot make.
	if _, err := (connectorclient.Entry{}).Load(file); err != nil {
		t.Fatal(err)
	}
	return listener, file
}

func (e *engine) send(value any) {
	e.write.Lock()
	defer e.write.Unlock()
	// A script may have dropped the connection, or the server left.
	_ = ipc.WriteFrame(e.conn, encode(e.t, value))
}

func (e *engine) answer(request wire.Request, status, code string, data any) {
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
	if data != nil {
		result.Data = encode(e.t, data)
	}
	e.send(wire.Response{
		Jsonrpc: "2.0",
		Id:      &request.Id,
		Result:  result,
	})
}

// serve plays the engine until the connection ends.
func (e *engine) serve() {
	defer e.end()
	if _, err := ipc.ReadFrame(e.conn); err != nil {
		return
	}
	e.send(peerBinding)
	for {
		data, err := ipc.ReadFrame(e.conn)
		if err != nil {
			return
		}
		var request wire.Request
		if wire.Validate("Request", data) != nil || json.Unmarshal(data, &request) != nil {
			e.t.Error("the engine got an invalid request")
			return
		}
		switch request.Method {
		case "core.handshake":
			e.answer(request, "ok", "", wire.Identity{
				ProtocolMajor:     wire.ProtocolMajor,
				ProtocolMinor:     wire.ProtocolMinor,
				BuildId:           "build",
				ProfileId:         "profile",
				BackendGeneration: "backend",
				Capabilities:      []string{"core.status"},
				MaxFrameBytes:     ipc.MaxFrameBytes,
			})
		case "computer.member.join":
			e.run.mu.Lock()
			e.joining++
			e.run.changed.Broadcast()
			e.run.mu.Unlock()
			if e.unjoined {
				continue
			}
			e.answer(request, "ok", "", nil)
		case "computer.member.observe":
			e.spawn(func() {
				select {
				case <-e.stopped:
					e.answer(request, "ok", "", wire.ComputerMemberState{Stopping: true})
				case <-e.done:
				}
			})
		case "computer.member.leave":
			e.note(&e.left, string(request.Params.Body))
			if e.busy > 0 {
				e.busy--
				e.answer(request, "refused", "COMPUTER_MCP_MEMBER_BUSY", nil)
				continue
			}
			e.answer(request, "ok", "", nil)
		default:
			var body struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(request.Params.Body, &body) != nil {
				e.t.Error("the engine got a call without a text")
			}
			if body.Text != "probe" {
				e.note(&e.asked, body.Text)
			}
			e.spawn(func() { e.act(request, body.Text) })
		}
	}
}

func (e *engine) note(list *[]string, text string) {
	e.run.mu.Lock()
	defer e.run.mu.Unlock()
	*list = append(*list, text)
	e.run.changed.Broadcast()
}

// act answers one call as its text says: "hold" first waits for the script.
func (e *engine) act(request wire.Request, text string) {
	word, held := strings.CutPrefix(text, "hold ")
	if held {
		select {
		case <-e.held:
		case <-e.done:
			return
		}
	}
	switch word {
	case "unknown":
		e.answer(request, "unknown", "COMPUTER_LOST", nil)
	case "refused":
		e.answer(request, "refused", "COMPUTER_REFUSED", nil)
	case "stopping":
		e.answer(request, "refused", "COMPUTER_MCP_STOPPING", nil)
	case "unavailable":
		e.answer(request, "unavailable", "COMPUTER_AWAY", nil)
	case "oversized":
		e.write.Lock()
		defer e.write.Unlock()
		_, _ = e.conn.Write([]byte{0, 0x20, 0, 0})
	case "phase":
		e.answer(request, "ok", "", map[string]string{"phase": "outcome_unknown"})
	case "fault":
		e.send(wire.Response{
			Jsonrpc: "2.0",
			Id:      &request.Id,
			Error: &wire.Fault{
				Code:    -32600,
				Message: "secret words of a peer",
			},
		})
	default:
		e.answer(request, "ok", "", map[string]string{"echo": text})
	}
}
