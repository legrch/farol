//go:build darwin || linux

package computer_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The transcripts hold the Go Computer MCP server to the JavaScript one it
// replaces: testdata/mcp/sessions.json is what the shipped JavaScript wrote
// for the scripts below, and the Go server must write the same bytes for the
// same bytes against the same engine peer. Only request IDs are normalised.
//
// FAROL_MCP_RECORD=1 runs the JavaScript server again and rewrites the file; it
// needs the pinned Node and node_modules.
const transcriptFile = "testdata/mcp/sessions.json"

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
	r.engine = &engine{t: t, run: r, held: make(chan struct{}), stopped: make(chan struct{}), done: make(chan struct{}), unjoined: s.unjoined}
	r.cmd = command(file)
	stdin, err := r.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	r.stdin = stdin
	// Own the pipe so Wait can observe an early exit without closing the
	// reader before the last answer has been read.
	stdout, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.stdout = stdout
	defer stdout.Close()
	r.cmd.Stdout = writer
	r.cmd.Stderr = r
	err = r.cmd.Start()
	_ = writer.Close()
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		_ = r.cmd.Wait()
		close(exited)
	}()
	var read chan struct{}
	// However the scene ends, nothing of it outlives it.
	defer func() {
		_ = listener.Close()
		<-accepted
		r.engine.end()
		_ = r.cmd.Process.Kill()
		if read != nil {
			<-read
		}
		<-exited
		r.engine.work.Wait()
	}()
	go func() {
		defer close(accepted)
		conn, err := listener.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				t.Error("accept", err)
			}
			return
		}
		r.engine.conn = conn
		r.engine.spawn(r.engine.serve)
	}()
	select {
	case <-accepted:
	case <-exited:
		t.Fatalf("%s: the server exited at startup: %s", s.name, r.cmd.ProcessState)
	case <-time.After(patience):
		t.Fatal("the server never connected")
	}
	read = make(chan struct{})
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
	select {
	case <-read:
	case <-time.After(patience):
		t.Fatalf("%s: the server's stdout never ended", s.name)
	}
	exit := "0"
	select {
	case <-exited:
		if !r.cmd.ProcessState.Success() {
			exit = r.cmd.ProcessState.String()
		}
	case <-time.After(patience):
		t.Fatalf("%s: the server never exited", s.name)
	}
	// The engine takes no more, and what it noted is complete.
	r.engine.end()
	r.engine.work.Wait()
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
			got := play(t, s, underTest)
			if !reflect.DeepEqual(got, recorded[i]) {
				t.Errorf("differs\n go %s\n js %s", encode(t, got), encode(t, recorded[i]))
			}
		})
	}
}

// The leave tells the engine of an effect whose answer the client did not get,
// and the effect is not sent again.
func TestAnEffectWhoseReplyIsNotTakenIsLeftUnresolved(t *testing.T) {
	failed := func(r *run) {
		r.await("trouble", func() bool { return strings.Contains(r.stderr.String(), "transport failed") })
	}
	got := play(t, scene{name: "a reply that the client does not take", steps: []step{send(initialize), answered(1),
		send(effect("2", "o1", "hold a")), asked(1), deaf, release, failed, eof}}, underTest)
	if !slices.Equal(got.Asked, []string{"hold a"}) || !slices.Equal(got.Left, []string{`{"effectsUnresolved":true}`}) || got.Exit != "0" {
		t.Errorf("%s", encode(t, got))
	}
}

// underTest is the Go server as this binary runs it.
func underTest(file string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "--launch-contract", file)
	cmd.Env = append(os.Environ(), serverVariable+"=1")
	return cmd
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
