//go:build darwin || linux

package handoff_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// The engine of the journeys is the real farol binary, started the way the
// desktop starts it, over its own profile, journal and settings document. The
// owner's window, the tunnel client and Codex are the test's own.

const (
	buildID    = "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"
	profileID  = "00000000-0000-4000-8000-0000000000f1"
	computerID = "00000000-0000-4000-8000-0000000000c1"
	// patience is how long one answer may take. A change has 29 s at most.
	patience = 40 * time.Second
	// rightsName is the variable the engine of the journeys reads its rights from.
	rightsName = "FAROL_JOURNEY_HANDOFF"
	// tunnelName is the file name the test binary is copied under to stand in for
	// the tunnel client.
	tunnelName = "tunnel-client"
)

// The test launch chooses the handoff rights. Without a packaged restricted
// shell, compose a test producer that refuses every launch before dispatch.
// This exercises the real admission and grant, never native shell execution.
const daemonTemporaryFile = "apps/engine/modules/task/infra/clients/boundary/process_" + runtime.GOOS + ".go"

var switched = []struct {
	file    string
	line    string
	instead string
}{
	{"apps/engine/modules/task/domain/task/handoff.go", "package task\n", "package task\n\nimport \"os\"\n"},
	{"apps/engine/modules/task/domain/task/handoff.go", "return HandoffRights{\n\t\tSee:     true,\n\t\tCreate:  true,\n\t\tControl: true,\n\t}",
		`return HandoffRights{See: os.Getenv("` + rightsName + `") != "", Create: os.Getenv("` + rightsName + `") == "create", Control: os.Getenv("` + rightsName + `") == "control"}`},
	// The journeys never find a Codex installed on the machine they run on: the one
	// place is that of the server that the stand-in Codex keeps in its own home.
	{"apps/engine/modules/task/infra/clients/filesystem/host.go", "return placesOf(home, architecture)",
		`return codex.Places{Fixed: []codex.Place{{Path: home + "/.codex/packages/app-server-daemon/current/bin/codex", Source: codex.SourceHomebrew}}}`},
	// What lies under that home is signed as OpenAI's Codex is. A stand-in shows
	// nothing of what a real signature does.
	{"apps/engine/modules/task/infra/clients/signature/client.go", "\"context\"\n", "\"context\"\n\t\"os\"\n\t\"strings\"\n"},
	{"apps/engine/modules/task/infra/clients/signature/client.go", "task/app/ports/client\"\n",
		"task/app/ports/client\"\n\t\"github.com/legrch/farol/apps/engine/modules/task/domain/codex\"\n"},
	{"apps/engine/modules/task/infra/clients/signature/client.go", "var _ clientport.Signatures = Client{}\n", `var _ clientport.Signatures = Client{}

type StandIn struct{}

func (StandIn) Inspect(_ context.Context, path string) codex.Inspection {
	signed := strings.HasPrefix(path, os.Getenv("HOME")+"/")
	return codex.Inspection{Verified: signed, Trusted: signed}
}
`},
	{"apps/engine/boot/container/task.go", "daemonclient.NewDaemon(a.home, work, signatureclient.New())", "daemonclient.NewDaemon(a.home, work, signatureclient.StandIn{})"},
	{"apps/engine/boot/container/task.go", "Signatures: signatureclient.New(),", "Signatures: signatureclient.StandIn{},"},
	// The sockets that its links lead to stay in a folder of the case.
	{daemonTemporaryFile, "package boundary\n", "package boundary\n\nimport \"os\"\n"},
	{daemonTemporaryFile, "const daemonTemporary = ", "var daemonTemporary = os.Getenv(\"HANDOFF_DAEMON_TEMPORARY\")\n\nconst _ = "},
	{"apps/engine/boot/container/connector.go", "import (\n", "import (\n\t\"os\"\n"},
	{"apps/engine/boot/container/connector.go", "return s.processes }", `
			if os.Getenv("HANDOFF_WITHHOLD_SHELL") == "1" {
				return nil
			}
			if s.processes == nil {
				return new(shellclient.Client)
			}
			return s.processes
		}`},
}

var journeyEngine struct {
	once      sync.Once
	directory string
	path      string
	unwired   string
	err       error
}

// buildEngine compiles the engine of the journeys once. unwired says why there is
// none in this tree.
func buildEngine(t *testing.T) (path, unwired string) {
	t.Helper()
	b := &journeyEngine
	b.once.Do(func() { b.err = build() })
	if b.err != nil {
		t.Fatal("the engine of the journeys was not built: ", b.err)
	}
	return b.path, b.unwired
}

func build() (err error) {
	b := &journeyEngine
	root, err := filepath.Abs("../../..")
	if err != nil {
		return err
	}
	if b.directory, err = temporary("handoff-engine-"); err != nil {
		return err
	}
	replaced := map[string]string{}
	launch, err := os.ReadFile(filepath.Join(root, switched[0].file))
	if err != nil {
		return err
	}
	if !strings.Contains(string(launch), "func SelectedRights() HandoffRights") {
		b.unwired = "the engine serves no handoff in this tree: no launch selects its HandoffRights"
	} else {
		for n, change := range switched {
			source := filepath.Join(root, change.file)
			from := source
			if changed, ok := replaced[source]; ok {
				from = changed
			}
			text, err := os.ReadFile(from)
			if err != nil {
				return err
			}
			if strings.Count(string(text), change.line) != 1 {
				return fmt.Errorf("%s has no single %q to switch", change.file, change.line)
			}
			to := filepath.Join(b.directory, strconv.Itoa(n)+".go")
			if err := os.WriteFile(to, []byte(strings.Replace(string(text), change.line, change.instead, 1)), 0600); err != nil {
				return err
			}
			replaced[source] = to
		}
	}
	overlay, err := json.Marshal(map[string]any{"Replace": replaced})
	if err != nil {
		return err
	}
	file := filepath.Join(b.directory, "overlay.json")
	if err := os.WriteFile(file, overlay, 0600); err != nil {
		return err
	}
	b.path = filepath.Join(b.directory, "farol")
	command := exec.Command("go", "build", "-trimpath", "-overlay", file, "-ldflags", "-X github.com/legrch/farol/apps/engine/boot.BuildID="+buildID, "-o", b.path, "./apps/engine/cmd/farol")
	command.Dir = root
	if out, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

// tunnelClient stands in for the tunnel client: its commands succeed, a run is
// healthy until it is ended, and what it was told is noted in HOME. It reaches no
// service.
func tunnelClient() int {
	note, err := os.OpenFile(filepath.Join(os.Getenv("HOME"), "tunnel-client.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return 1
	}
	if _, err := note.WriteString(strings.Join(os.Args[1:], " ") + "\n"); err != nil || note.Close() != nil {
		return 1
	}
	if len(os.Args) < 2 || os.Args[1] != "run" {
		return 0
	}
	flags := map[string]string{}
	for i := 2; i+1 < len(os.Args); i += 2 {
		flags[os.Args[i]] = os.Args[i+1]
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 1
	}
	address := []byte("http://" + listener.Addr().String())
	// The engine refuses an empty health file, so it appears whole.
	written := flags["--health.url-file"] + ".new"
	if os.WriteFile(flags["--pid.file"], []byte("stand-in"), 0600) != nil || os.WriteFile(written, address, 0600) != nil ||
		os.Rename(written, flags["--health.url-file"]) != nil {
		return 1
	}
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	_ = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.String() {
		case "/readyz":
		case "/health?details=true":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema_version": 1,
				"live":           true,
				"ready":          true,
				"snapshot_at":    time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
				"runtime": map[string]any{
					"instance_id": "stand-in-" + strconv.Itoa(os.Getpid()),
					"started_at":  at,
					"lifecycle":   "running",
				},
				"components": map[string]any{"control-plane": map[string]any{
					"status":      "ok",
					"state":       "polling",
					"limited":     false,
					"observed_at": at,
					"details": map[string]any{
						"last_attempt":             at,
						"last_success":             at,
						"consecutive_failures":     0,
						"current_poll_age_seconds": 0,
						"configured_wait_seconds":  30,
						"effective_wait_seconds":   30,
						"deadline_seconds":         45,
					},
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	return 0
}

// line is one end of a framed wire: the window's private pipes or a connector's
// socket.
type line struct {
	t       *testing.T
	send    io.Writer
	context *wire.Context

	mu      sync.Mutex
	count   int
	waiting map[string]chan *wire.Response
	ended   bool
}

func newLine(t *testing.T, send io.Writer, receive io.Reader) *line {
	l := &line{
		t:       t,
		send:    send,
		waiting: map[string]chan *wire.Response{},
	}
	go func() {
		for {
			raw, err := ipc.ReadFrame(receive)
			var response wire.Response
			if err != nil || json.Unmarshal(raw, &response) != nil {
				break
			}
			if response.Id == nil {
				continue
			}
			l.mu.Lock()
			if answer := l.waiting[*response.Id]; answer != nil {
				answer <- &response
				delete(l.waiting, *response.Id)
			}
			l.mu.Unlock()
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		l.ended = true
		for _, answer := range l.waiting {
			close(answer)
		}
		l.waiting = nil
	}()
	return l
}

// ask sends one request. The answer is nil where the wire ended before it came or
// it did not come in time: what became of the request is not known then.
func (l *line) ask(method string, body any, operation string) <-chan *wire.Response {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	out, answer := make(chan *wire.Response, 1), make(chan *wire.Response, 1)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ended {
		out <- nil
		return out
	}
	l.count++
	id := "desktop-call:c0000000-0000-4000-8000-000000000001:" + strconv.Itoa(l.count)
	request := wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  method,
		Params: wire.Call{
			Context: l.context,
			Body:    raw,
		},
	}
	if operation != "" {
		request.Params.OperationId = &operation
	}
	frame, err := json.Marshal(request)
	if err != nil {
		panic(err)
	}
	l.waiting[id] = answer
	go func() {
		select {
		case response := <-answer:
			out <- response
		case <-time.After(patience):
			out <- nil
		}
	}()
	// A pipe or a socket takes a request of this size at once.
	_ = ipc.WriteFrame(l.send, frame)
	return out
}

// await fails as soon as the engine answers without reaching the held request.
// ask also bounds the wait if the engine never answers.
func (m *machine) await(arrived <-chan struct{}, asked <-chan *wire.Response) {
	m.t.Helper()
	select {
	case <-arrived:
	case answer := <-asked:
		m.t.Fatal("the request ended before reaching Codex: ", told(answer))
	}
}

// told is an answer as a failure shows it.
func told(response *wire.Response) string {
	switch {
	case response == nil:
		return "no answer"
	case response.Result == nil:
		return "a protocol error"
	default:
		return response.Result.Status + " " + text(response.Result.Code) + " " + string(response.Result.Data)
	}
}

// call answers one request that the engine must have answered.
func (l *line) call(method string, body any, operation string) wire.Outcome {
	l.t.Helper()
	response := <-l.ask(method, body, operation)
	if response == nil {
		l.t.Fatal(method, " was not answered")
	}
	if response.Error != nil {
		return wire.Outcome{
			Status: "protocol",
			Code:   &response.Error.Message,
		}
	}
	return *response.Result
}

// ok is the body of one request that must succeed.
func ok[T any](l *line, method, shape string, body any, operation string) T {
	l.t.Helper()
	outcome := l.call(method, body, operation)
	if outcome.Status != "ok" {
		l.t.Fatal(method, " ", outcome.Status, " ", text(outcome.Code), " ", string(outcome.Data))
	}
	return read[T](l.t, shape, outcome)
}

func read[T any](t *testing.T, shape string, outcome wire.Outcome) (out T) {
	t.Helper()
	if shape != "" {
		if err := wire.Validate(shape, outcome.Data); err != nil {
			t.Fatal(shape, " ", err, " ", string(outcome.Data))
		}
	}
	must(t, json.Unmarshal(outcome.Data, &out))
	return out
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// machine is one Mac: the engine's profile, the owner's project and the Codex
// that runs beside it. It outlives every engine.
type machine struct {
	withholdShell bool
	t             *testing.T
	root          string
	rights        string
	binary        string
	codex         *appServer
	project       string
	// What the owner selects: the proxy, where its server listens, the project of
	// the route and the tunnel client.
	executable string
	socket     string
	// stand is where that executable stands, with what its check answers.
	stand     string
	projectID string
	// daemonTemporary is where the link of the control socket leads, and listed
	// the ID that each project was last listed under.
	daemonTemporary string
	managed         string
	link            string
	listed          map[string]string
	// shared are the controls that the program of Codex's server proves, whatever
	// the Codex the owner selected proves of the saved route.
	shared []string
	tunnel wire.ComputerTunnelExecutable

	// folder is the name the engine gave the project's folder.
	folder string
	// changes numbers what the window asked for.
	changes int
	// before says how the last engine ended: "", "retired" or "killed".
	before    string
	engine    *engine
	chat      *line
	execution wire.ComputerConnectorExecution
	// version is the Codex the owner chose, and controls the further controls its
	// schema proves.
	version  string
	controls []string
	// served are the methods the connector offered its MCP process.
	served []string
}

// newMachine stays below the checkout: on Linux no profile may have the shared
// /tmp as an ancestor. Codex listens below /tmp, for a socket path is short.
func newMachine(t *testing.T, rights string) *machine {
	t.Helper()
	binary, unwired := buildEngine(t)
	if unwired != "" && rights != "" {
		t.Skip(unwired)
	}
	proxy, _ := buildProxy(t)
	parent, err := filepath.Abs(filepath.Join("..", "..", "..", "_output", "tmp"))
	must(t, err)
	must(t, os.MkdirAll(parent, 0700))
	root, err := os.MkdirTemp(parent, "handoff-")
	must(t, err)
	root, err = filepath.EvalSymlinks(root)
	must(t, err)
	m := &machine{
		t:         t,
		root:      root,
		rights:    rights,
		binary:    binary,
		projectID: "11111111-1111-4111-8111-111111111111",
		project:   filepath.Join(root, "project"),
		controls:  []string{"message", "interrupt"},
		shared:    []string{"message", "interrupt"},
	}
	t.Cleanup(func() {
		for _, contract := range m.contracts() {
			if private := filepath.Dir(contract); strings.HasPrefix(filepath.Base(private), "farol-mcp-") {
				_ = os.RemoveAll(private) // A killed engine leaves its connector's root.
			}
		}
		must(t, os.RemoveAll(root))
	})
	for _, name := range []string{"state/go-core/computer/mutations", "state/go-core/chat", "state/go-core/task", "home", "bin", "tmp", "codex",
		"project/.git/objects", "project/.git/refs/heads"} {
		must(t, os.MkdirAll(m.at(name), 0700))
	}
	// The profile was named before, so that the cases know its ID.
	must(t, os.WriteFile(m.at("state/go-core/profile.json"),
		[]byte(`{"schema":"farol-native-profile/2","profileId":"`+profileID+`","computerId":"`+computerID+`"}`+"\n"), 0600))
	must(t, os.WriteFile(m.at("project/.git/HEAD"), []byte("ref: refs/heads/main\n"), 0600))
	must(t, os.WriteFile(m.at("project/.git/refs/heads/main"), []byte(revision+"\n"), 0600))
	m.settings()
	m.placeTunnel()

	server, err := temporary("handoff-codex-")
	must(t, err)
	t.Cleanup(func() { must(t, os.RemoveAll(server)) })
	m.placeCodex(server, proxy)
	home := m.shareCodex(proxy)
	m.codex = &appServer{
		home:        home,
		projectID:   m.projectID,
		projectPath: m.project,
		model:       "stand-in-model",
		effort:      "high",
	}
	serve(t, m.socket, m.codex)
	t.Cleanup(func() {
		if again := m.codex.repeated(); len(again) != 0 {
			t.Error("an effect reached Codex more than once: ", again)
		}
	})
	return m
}

func (m *machine) at(relative string) string { return filepath.Join(m.root, relative) }

// placeTunnel copies the test binary as the owner's tunnel client. No process may
// be forked while the copy is open for writing, or Linux refuses to run it.
func (m *machine) placeTunnel() {
	m.t.Helper()
	image, err := os.ReadFile(os.Args[0])
	must(m.t, err)
	path := m.at("bin/" + tunnelName)
	syscall.ForkLock.RLock()
	err = os.WriteFile(path, image, 0700)
	syscall.ForkLock.RUnlock()
	must(m.t, err)
	sum := sha256.Sum256(image)
	m.tunnel = wire.ComputerTunnelExecutable{
		Path:   path,
		Sha256: hex.EncodeToString(sum[:]),
	}
}

var contract = regexp.MustCompile(`'--launch-contract' '([^']+)'`)

// contracts are the launch files the tunnel clients were given, in their order.
func (m *machine) contracts() (files []string) {
	said, _ := os.ReadFile(m.at("home/tunnel-client.log"))
	for _, named := range contract.FindAllStringSubmatch(string(said), -1) {
		files = append(files, named[1])
	}
	return files
}

// engine is one run of farol as the desktop holds it.
type engine struct {
	*line
	m        *machine
	command  *exec.Cmd
	input    io.WriteCloser
	said     bytes.Buffer
	exited   chan struct{}
	exit     error
	lifetime string
	over     bool
	pushes   int
	fresh    bool
}

// launch is one farol command with the machine's own environment.
func (m *machine) launch(name string, flags ...string) *exec.Cmd {
	m.t.Helper()
	command := exec.Command(m.binary, append([]string{name}, flags...)...)
	command.Env = []string{"HOME=" + m.at("home"), "PATH=/usr/bin:/bin", rightsName + "=" + m.rights, "HANDOFF_DAEMON_TEMPORARY=" + m.daemonTemporary}
	if m.withholdShell {
		command.Env = append(command.Env, "HANDOFF_WITHHOLD_SHELL=1")
	}
	command.Dir = m.at("home")
	return command
}

// binding are the flags of a one-shot command over this profile.
func (m *machine) binding() []string {
	m.t.Helper()
	info, err := os.Lstat(m.at("state/go-core"))
	must(m.t, err)
	stat := info.Sys().(*syscall.Stat_t)
	return []string{"--profile", profileID, "--profile-root", m.at("state/go-core"),
		"--profile-device", strconv.FormatUint(uint64(stat.Dev), 10), "--profile-inode", strconv.FormatUint(stat.Ino, 10)}
}

// start runs the next engine over this profile and makes the handshake.
func (m *machine) start() {
	m.t.Helper()
	e := &engine{
		m:        m,
		exited:   make(chan struct{}),
		lifetime: "host-" + strconv.FormatInt(time.Now().UnixNano(), 36),
		fresh:    m.before == "killed",
	}
	how := []string{}
	switch m.before {
	case "retired":
		how = []string{"--previous-host-drain-confirmed"}
	case "killed":
		how = []string{"--startup-mode", "fresh"}
	}
	e.command = m.launch("serve", append([]string{"--owner", "owner-desktop", "--computer", computerID, "--home", m.at("home"),
		"--host-lifetime", e.lifetime, "--child-launch", e.lifetime + "-1", "--state-directory", m.at("state"),
		"--codex-read-host", "codex", "--codex-read-temp", m.at("codex")}, how...)...)
	e.command.Stderr = &e.said
	input, err := e.command.StdinPipe()
	must(m.t, err)
	receive, send, err := os.Pipe()
	must(m.t, err)
	e.command.Stdout = send
	must(m.t, e.command.Start())
	must(m.t, send.Close())
	go func() { e.exit = e.command.Wait(); close(e.exited) }()
	e.input, e.line, m.engine, m.before = input, newLine(m.t, input, receive), e, "killed"
	m.t.Cleanup(func() {
		defer receive.Close()
		if !e.over {
			e.kill()
		}
		if m.t.Failed() {
			m.t.Logf("an engine ended with %v and said: %s", e.exit, e.said.String())
		}
	})
	hello := e.call("core.handshake", wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       buildID,
		ProfileId:     profileID,
	}, "")
	if hello.Status != "ok" {
		m.t.Fatal("handshake ", hello.Status, text(hello.Code))
	}
	e.context = &hello.Context
}

// kill ends the engine without a word: no handler and no flush runs.
func (e *engine) kill() {
	e.over = true
	_ = e.command.Process.Kill()
	<-e.exited
	_ = e.input.Close()
}

// retire is the desktop's Quit: it retires the run, lets the engine leave by
// itself and records the exit for the next one.
func (e *engine) retire() {
	t := e.m.t
	t.Helper()
	id := "handoff-" + e.context.BackendGeneration
	prepared := ok[wire.CoreRetirementPrepared](e.line, "core.retirement.prepare", "CoreRetirementPrepared", wire.CoreRetirementPrepare{HandoffId: id}, "retire-"+id)
	acknowledged := ok[wire.CoreRetirementAcknowledged](e.line, "core.retirement.ack", "CoreRetirementAcknowledged",
		wire.CoreRetirementACK{
			HandoffId:     id,
			ReceiptDigest: prepared.ReceiptDigest,
		}, "ack-"+id)
	closing := true
	e.call("operation.log.flush", wire.OperationLogFlushRequest{
		Writer:  "desktop",
		Closing: &closing,
	}, "")
	e.over = true
	_ = e.input.Close()
	select {
	case <-e.exited:
	case <-time.After(patience):
		_ = e.command.Process.Kill()
		t.Fatal("the retired engine did not leave")
	}
	must(t, e.exit)

	observation, err := json.Marshal(wire.CoreTerminalObservation{
		HandoffId:         acknowledged.HandoffId,
		ReceiptDigest:     acknowledged.ReceiptDigest,
		AckDigest:         acknowledged.AckDigest,
		BackendGeneration: e.context.BackendGeneration,
		HostLifetimeId:    e.lifetime,
		ChildLaunchId:     e.lifetime + "-1",
		ExitCode:          "0",
	})
	must(t, err)
	receive, confirm, err := os.Pipe()
	must(t, err)
	defer confirm.Close()
	command := e.m.launch("record-native-terminal", append(e.m.binding(), "--receipt-fd=3")...)
	command.Stdin, command.ExtraFiles = bytes.NewReader(observation), []*os.File{receive}
	reply, err := command.StdoutPipe()
	must(t, err)
	must(t, command.Start())
	must(t, receive.Close())
	said, err := io.ReadAll(reply)
	must(t, err)
	_, err = confirm.Write(said)
	must(t, err)
	must(t, confirm.Close())
	must(t, command.Wait())
	e.m.before = "retired"
}

// connect starts the connector over what the owner approved and joins it as the
// MCP process does: the launch file names the socket.
func (m *machine) connect() {
	t, e := m.t, m.engine
	t.Helper()
	e.push()
	if len(m.contracts()) == 0 {
		key := strings.Repeat("k", 32)
		made := ok[wire.ComputerConnectorConnected](e.line, "computer.connector.connect", "ComputerConnectorConnected",
			wire.ComputerConnectorConnect{
				ComputerId: computerID,
				Revision:   strconv.FormatUint(m.saved().Revision, 10),
				TunnelId:   "tunnel_" + strings.Repeat("a", 32),
				Key:        &key,
			}, "connect")
		if made.Status != "done" {
			t.Fatal("connect ", made.Status, " ", text(made.Code))
		}
	} else if made := ok[wire.ComputerConnectorStarted](e.line, "computer.connector.start", "ComputerConnectorStarted",
		wire.ComputerConnectorStart{Kind: "start"}, m.next("start")); made.Status != "done" {
		t.Fatal("the connector's start ", made.Status, " ", text(made.Code))
	}
	contracts := m.contracts()
	raw, err := os.ReadFile(contracts[len(contracts)-1])
	must(t, err)
	var launch struct {
		Opened wire.ComputerConnectorOpened
	}
	must(t, json.Unmarshal(raw, &launch))
	stream, err := net.Dial("unix", launch.Opened.Endpoint.SocketPath)
	must(t, err)
	t.Cleanup(func() { _ = stream.Close() })
	hello, err := json.Marshal(wire.ComputerConnectorHello{
		Binding: launch.Opened.Endpoint.Binding,
		Token:   launch.Opened.Endpoint.Token,
	})
	must(t, err)
	must(t, ipc.WriteFrame(stream, hello))
	_, err = ipc.ReadFrame(stream)
	must(t, err)
	binding := launch.Opened.Endpoint.Binding
	m.chat = newLine(t, stream, stream)
	m.execution = launch.Opened.Execution
	shake := m.chat.call("core.handshake", wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       binding.BuildId,
		ProfileId:     binding.ProfileId,
	}, "")
	if shake.Status != "ok" {
		t.Fatal("the connector's handshake ", shake.Status, text(shake.Code))
	}
	m.chat.context = &shake.Context
	m.served = read[wire.Identity](t, "Identity", shake).Capabilities
	sum := sha256.Sum256(raw)
	if joined := m.chat.call("computer.member.join", wire.ComputerMemberJoin{Digest: hex.EncodeToString(sum[:])}, ""); joined.Status != "ok" {
		t.Fatal("join ", joined.Status, text(joined.Code))
	}
}

// disconnect is the owner's Stop of the connector.
func (m *machine) disconnect() {
	m.t.Helper()
	m.chat.call("computer.member.leave", wire.ComputerMemberLeave{}, "")
	if stopped := ok[wire.ComputerConnectorStopped](m.engine.line, "computer.connector.stop", "ComputerConnectorStopped",
		wire.ComputerConnectorStop{Kind: "owner"}, m.next("stop")); stopped.Status != "done" {
		m.t.Fatal("the connector's stop ", stopped.Status, " ", text(stopped.Code))
	}
}

// reconnect is another connector over the same engine.
func (m *machine) reconnect() {
	m.t.Helper()
	m.disconnect()
	m.connect()
}

// restart ends the engine as how says and starts the next one.
func (m *machine) restart(how string) {
	m.t.Helper()
	m.end(how)
	m.start()
	m.engine.push()
	m.publish()
}

func (m *machine) end(how string) {
	m.t.Helper()
	if how == "retired" {
		m.engine.retire()
	} else {
		m.engine.kill()
	}
}

// replace is a restart after which the owner checks Codex again, as a change of
// a task asks, and the owner connects again.
func (m *machine) replace(how string) {
	m.t.Helper()
	m.restart(how)
	m.selectCodex(m.version)
	m.connect()
}

// push says what the desktop knows, which opens admission.
func (e *engine) push() {
	e.m.t.Helper()
	e.pushes++
	home, temp := e.m.at("home"), e.m.at("tmp")
	// The desktop's one recovery, before which no connector starts. Without an
	// open registry it concludes and answers no state.
	if e.pushes == 1 {
		e.line.call("task.context.recover", wire.Empty{}, "recover")
	}
	applied := ok[wire.ComputerDesktopFactsResponse](e.line, "computer.desktop.facts", "ComputerDesktopFactsResponse",
		wire.ComputerDesktopFactsRequest{
			Counter: strconv.Itoa(e.pushes),
			Fresh:   e.fresh,
			Resources: &wire.ComputerDesktopResources{
				Executable: e.m.tunnel.Path,
				Directory:  temp,
				Home:       &home,
				Temp:       &temp,
				Client:     &e.m.tunnel,
			},
		},
		"push-"+strconv.Itoa(e.pushes))
	if !applied.Applied {
		e.m.t.Fatal("the desktop's facts were not taken")
	}
}

func (m *machine) next(name string) string {
	m.changes++
	return name + "-" + strconv.Itoa(m.changes)
}
