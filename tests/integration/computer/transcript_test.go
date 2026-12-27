//go:build darwin || linux

package computer_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// The transcripts hold the Go Computer MCP server to the JavaScript one it
// replaces: testdata/mcp/transcripts.json is what the shipped JavaScript wrote
// for the scripts below, and the Go server must write the same bytes for the
// same bytes against the same engine peer. Only request IDs are normalised.
//
// FAROL_MCP_RECORD=1 runs the JavaScript server again and rewrites the file; it
// needs the pinned Node and node_modules.
const transcriptFile = "testdata/mcp/transcripts.json"

// serverVariable makes this test binary the Go server under test.
const serverVariable = "FAROL_MCP_SERVER_UNDER_TEST"

// patience bounds every wait of a script. Nothing is ordered by it.
const patience = time.Minute

func TestMain(m *testing.M) {
	if os.Getenv(serverVariable) != "" {
		os.Exit(serveUnderTest(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// transcript is everything a server showed for one script.
type transcript struct {
	Name   string   `json:"name"`
	Stdout []string `json:"stdout"`
	Stderr string   `json:"stderr"`
	Exit   string   `json:"exit"`
	// Asked are the tools' calls that reached the engine, Left the bodies of
	// the departures.
	Asked []string `json:"asked"`
	Left  []string `json:"left"`
}

type step func(*run)

// scene is what a client, the system and the engine do, in order. The answers of
// one with concurrent requests may come in any order.
type scene struct {
	name       string
	concurrent bool
	// unjoined is an engine that never answers the join.
	unjoined bool
	steps    []step
}

// run is one server process and the engine it is connected to.
type run struct {
	t      *testing.T
	engine *engine
	stdin  io.WriteCloser
	cmd    *exec.Cmd

	mu      sync.Mutex
	changed *sync.Cond
	lines   []string
	probes  []string
	stdout  io.Closer
	stderr  bytes.Buffer
}

// Write takes the server's stderr.
func (r *run) Write(data []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.changed.Broadcast()
	return r.stderr.Write(data)
}

// await waits until the server and the engine reach a state.
func (r *run) await(what string, reached func() bool) {
	r.t.Helper()
	expired := time.AfterFunc(patience, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.changed.Broadcast()
	})
	defer expired.Stop()
	deadline := time.Now().Add(patience)
	r.mu.Lock()
	defer r.mu.Unlock()
	for !reached() {
		if time.Now().After(deadline) {
			r.t.Fatalf("no %s; stdout %q, asked %q", what, r.lines, r.engine.asked)
		}
		r.changed.Wait()
	}
}

func send(lines ...string) step {
	return raw(strings.Join(lines, "\n") + "\n")
}

func raw(text string) step {
	return func(r *run) {
		if _, err := io.WriteString(r.stdin, text); err != nil {
			r.t.Error("stdin", err)
		}
	}
}

// answered waits for n lines of stdout in all.
func answered(n int) step {
	return func(r *run) { r.await("answer", func() bool { return len(r.lines) >= n }) }
}

// asked waits for n tool calls at the engine in all.
func asked(n int) step {
	return func(r *run) { r.await("call", func() bool { return len(r.engine.asked) >= n }) }
}

func eof(r *run)  { _ = r.stdin.Close() }
func term(r *run) { _ = r.cmd.Process.Signal(syscall.SIGTERM) }

// release answers every held call, stop tells the member of a Stop and drop
// ends the connection.
func release(r *run) { close(r.engine.held) }
func stop(r *run)    { close(r.engine.stopped) }
func drop(r *run)    { _ = r.engine.conn.Close() }

func joining(r *run) {
	r.await("join", func() bool { return r.engine.joining == 1 })
}

func deaf(r *run) { _ = r.stdout.Close() }
func busy(r *run) { r.engine.busy = 2 }

// troubled sends pings until the server finds that nobody reads. One write may
// still succeed: a process that another test is starting holds a copy of the
// closed descriptor until it executes.
func troubled(r *run) {
	r.await("trouble", func() bool {
		if strings.Contains(r.stderr.String(), "transport failed") {
			return true
		}
		_, _ = io.WriteString(r.stdin, ask("1", "ping", "")+"\n")
		time.AfterFunc(100*time.Millisecond, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.changed.Broadcast()
		})
		return false
	})
}

// stopped waits until the server refuses new calls. The probes are left out of
// the transcript: their number is chance.
func stopped(r *run) {
	for sent := 1; ; sent++ {
		send(read(`"probe"`, "probe"))(r)
		r.await("probe", func() bool { return len(r.probes) >= sent })
		r.mu.Lock()
		refused := strings.Contains(r.probes[sent-1], "COMPUTER_MCP_STOPPING")
		r.mu.Unlock()
		if refused {
			return
		}
	}
}

// engine is the scripted peer: the socket protocol of the core, a member that
// is always admitted, and two methods that do what the text of a call says.
type engine struct {
	t             *testing.T
	run           *run
	conn          net.Conn
	write         sync.Mutex
	held, stopped chan struct{}
	asked, left   []string
	busy          int // leaves still to refuse
	unjoined      bool
	joining       int
}

var (
	peerBinding = wire.ComputerConnectorBinding{BuildId: "build", ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: "1"}
	peerToken   = strings.Repeat("5ec7e7", 10) + "abcd"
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
		"schema": "farol-go-connector/1", "lifecycleRoot": root, "challengeSha256": strings.Repeat("c", 64),
		"opened": wire.ComputerConnectorOpened{
			AdmissionOperationId: "admission",
			Endpoint:             wire.ComputerConnectorEndpoint{Binding: peerBinding, SocketPath: socket, Token: peerToken},
			Execution:            wire.ComputerConnectorExecution{OwnerId: "owner", SessionId: "session", TaskId: "task", TaskEpoch: "1", ParticipantId: "participant", TurnId: "turn", Generation: "1"},
		},
	})
	if err := os.WriteFile(file, data, 0o600); err != nil {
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
	result := &wire.Outcome{Status: status, RequestId: request.Id, OperationId: request.Params.OperationId, Context: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}}
	if code != "" {
		result.Code = &code
	}
	if data != nil {
		result.Data = encode(e.t, data)
	}
	e.send(wire.Response{Jsonrpc: "2.0", Id: &request.Id, Result: result})
}

// serve plays the engine until the connection ends.
func (e *engine) serve() {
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
			e.answer(request, "ok", "", wire.Identity{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: "build", ProfileId: "profile",
				BackendGeneration: "backend", Capabilities: []string{"core.status"}, MaxFrameBytes: ipc.MaxFrameBytes})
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
			go func() {
				<-e.stopped
				e.answer(request, "ok", "", wire.ComputerMemberState{Stopping: true})
			}()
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
			go e.act(request, body.Text)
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
		<-e.held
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
		e.send(wire.Response{Jsonrpc: "2.0", Id: &request.Id, Error: &wire.Fault{Code: -32600, Message: "secret words of a peer"}})
	default:
		e.answer(request, "ok", "", map[string]string{"echo": text})
	}
}

var requestIDs = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|desktop-call:<id>:[0-9]+`)

// anonymous replaces request IDs, twice: the engine's hold a UUID in them.
func anonymous(text string) string {
	return requestIDs.ReplaceAllString(requestIDs.ReplaceAllString(text, "<id>"), "<id>")
}

// play runs one script against the server that command starts.
func play(t *testing.T, s scene, command func(file string) *exec.Cmd) transcript {
	t.Helper()
	listener, file := publish(t)
	r := &run{t: t}
	r.changed = sync.NewCond(&r.mu)
	r.engine = &engine{t: t, run: r, held: make(chan struct{}), stopped: make(chan struct{}), unjoined: s.unjoined}
	r.cmd = command(file)
	stdin, err := r.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	r.stdin = stdin
	stdout, err := r.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	r.stdout = stdout
	r.cmd.Stderr = r
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.cmd.Process.Kill() })
	accepted := make(chan struct{})
	go func() {
		defer close(accepted)
		conn, err := listener.Accept()
		if err != nil {
			t.Error("accept", err)
			return
		}
		r.engine.conn = conn
		go r.engine.serve()
	}()
	select {
	case <-accepted:
	case <-time.After(patience):
		t.Fatal("the server never connected")
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		lines := bufio.NewReader(stdout)
		for {
			line, err := lines.ReadString('\n')
			if line != "" {
				r.mu.Lock()
				if strings.HasSuffix(line, `"id":"probe"}`+"\n") {
					r.probes = append(r.probes, line)
				} else {
					r.lines = append(r.lines, anonymous(line))
				}
				r.changed.Broadcast()
				r.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	for _, step := range s.steps {
		step(r)
	}
	<-read
	exit := "0"
	if err := r.cmd.Wait(); err != nil {
		exit = err.Error()
	}
	_ = r.engine.conn.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.Contains(r.stderr.String(), peerToken) || strings.Contains(r.stderr.String(), file) {
		t.Error("stderr names the token or the launch file")
	}
	if s.concurrent {
		slices.Sort(r.lines)
		slices.Sort(r.engine.asked)
	}
	return transcript{Name: s.name, Stdout: append([]string{}, r.lines...), Stderr: r.stderr.String(), Exit: exit,
		Asked: append([]string{}, r.engine.asked...), Left: append([]string{}, r.engine.left...)}
}

func TestTheGoServerWritesWhatTheJavaScriptOneWrote(t *testing.T) {
	if os.Getenv("FAROL_MCP_RECORD") != "" {
		record(t)
	}
	data, err := os.ReadFile(transcriptFile)
	if err != nil {
		t.Fatal(err)
	}
	var recorded []transcript
	if err := json.Unmarshal(data, &recorded); err != nil {
		t.Fatal(err)
	}
	if len(recorded) != len(scenes()) {
		t.Fatalf("%d transcripts for %d scripts", len(recorded), len(scenes()))
	}
	for i, s := range scenes() {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			got := play(t, s, func(file string) *exec.Cmd {
				cmd := exec.Command(os.Args[0], "--launch-contract", file)
				cmd.Env = append(os.Environ(), serverVariable+"=1")
				return cmd
			})
			if !reflect.DeepEqual(got, recorded[i]) {
				t.Errorf("differs\n go %s\n js %s", encode(t, got), encode(t, recorded[i]))
			}
		})
	}
}

func record(t *testing.T) {
	t.Helper()
	bundled := filepath.Join(t.TempDir(), "server.cjs")
	bundle := exec.Command("node", "tests/integration/computer/testdata/mcp/bundle.mjs", bundled)
	bundle.Dir = "../../.."
	if out, err := bundle.CombinedOutput(); err != nil {
		t.Fatalf("bundle: %v %s", err, out)
	}
	recorded := []transcript{}
	for _, s := range scenes() {
		recorded = append(recorded, play(t, s, func(file string) *exec.Cmd {
			return exec.Command("node", bundled, "--launch-contract", file)
		}))
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(recorded); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcriptFile, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
