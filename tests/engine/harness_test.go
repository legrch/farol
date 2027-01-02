//go:build darwin || linux

// Package engine is one hermetic journey of the whole engine. It builds the
// real farol binary, starts it the way the desktop does (private pipes, a
// qualified profile, the handshake) and walks the product's main path over the
// published wire and the connector's private socket. No desktop, browser,
// network, account or installed state takes part; consent, the browser page, the
// MCP adapter and the tunnel client are the test's own.
package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

const (
	// buildID is linked into the binary; the connector and the tunnel accept
	// only a digest.
	buildID    = "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"
	profileID  = "00000000-0000-4000-8000-0000000000f1" // the desktop draws a UUID
	ownerID    = "owner-desktop"
	computerID = "00000000-0000-4000-8000-0000000000c1"
	// answerBound is how long one reply may take. A reply that did not come is
	// unknown: nothing is asked again.
	answerBound = 20 * time.Second
)

// binary is the engine under test, built once for the package.
var binary string

// engineFlags are what a run adds to that build, and engineEnvironment to the
// environment the engine starts with.
var engineFlags, engineEnvironment []string

// prepared adds to both, once the run's flags are read and with a directory of
// its own to write in. Nil where a run adds nothing.
var prepared func(directory string) error

// faultSample is how far apart the cases are that the fault table runs.
var faultSample = 1

func TestMain(m *testing.M) {
	// Run as a copy under the client's name, this binary is the stand-in.
	if filepath.Base(os.Args[0]) == standInName {
		os.Exit(tunnelClient())
	}
	flag.Parse()
	os.Exit(run(m))
}

func run(m *testing.M) int {
	directory, err := os.MkdirTemp("", "farol-engine-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(directory)
	binary = filepath.Join(directory, "farol")
	if prepared != nil {
		if err := prepared(directory); err != nil {
			fmt.Fprintln(os.Stderr, "prepare the engine:", err)
			return 1
		}
	}
	arguments := append([]string{"build", "-trimpath", "-ldflags", "-X github.com/legrch/farol/apps/engine/boot.BuildID=" + buildID, "-o", binary}, engineFlags...)
	build := exec.Command("go", append(arguments, "./apps/engine/cmd/farol")...)
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build the engine: %v\n%s", err, out)
		return 1
	}
	return m.Run()
}

// fixture is one machine: a private profile, a HOME, the desktop's state
// directory and the folders the owner may approve.
type fixture struct {
	root      string
	profile   string
	home      string
	state     string
	workspace string
	device    uint64
	inode     uint64
	// before is how the last engine over this profile ended, which decides how
	// the desktop launches the next one.
	before ending
	// client is the stand-in, once it was placed.
	client *tunnel
	// folder is the approved folder's name, which the engine gave it.
	folder string
	// wrap changes how the engine's process is started, and answers what is to
	// be done once it was.
	wrap func(*testing.T, *exec.Cmd) func()
	// starter, where set, starts an engine's process in the stead of watched and
	// closes its exited once the process left.
	starter func(*testing.T, *engine)
}

type ending int

const (
	never   ending = iota // no engine ran yet
	retired               // the desktop retired it before the pipe closed
	dirty                 // it was killed, or left without a retirement
)

// newFixture stays below the checkout: on Linux no profile may have the shared
// /tmp as an ancestor.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	parent := filepath.Join("..", "..", "_output", "tmp")
	must(t, os.MkdirAll(parent, 0700))
	root, err := os.MkdirTemp(parent, "engine-")
	must(t, err)
	fx := &fixture{}
	t.Cleanup(func() {
		// A killed engine leaves its connector's private root.
		for _, contract := range fx.contracts(t) {
			if private := filepath.Dir(contract); strings.HasPrefix(filepath.Base(private), "farol-mcp-") {
				_ = os.RemoveAll(private)
			}
		}
		must(t, os.RemoveAll(root))
	})
	// Absolute first: a relative path takes its prefix from the working directory
	// as it was entered, links included, and the engine refuses such a root.
	root, err = filepath.Abs(root)
	must(t, err)
	root, err = filepath.EvalSymlinks(root)
	must(t, err)
	fx.root = root
	// The app keeps the profile in its state directory under this name, and the
	// engine finds the desktop's own files beside it.
	const core = "state/go-core"
	for _, name := range []string{"state", core, core + "/computer", core + "/computer/mutations", core + "/chat", core + "/task", "home", "workspace"} {
		must(t, os.Mkdir(filepath.Join(root, name), 0700))
	}
	fx.profile, fx.home, fx.state, fx.workspace = filepath.Join(root, core), filepath.Join(root, "home"), filepath.Join(root, "state"), filepath.Join(root, "workspace")
	fx.device, fx.inode = identity(t, fx.profile)
	// The profile was named before, so that the cases know its ID.
	fx.write(t, core+"/profile.json", `{"schema":"farol-native-profile/2","profileId":"`+profileID+`","computerId":"`+computerID+`"}`+"\n")
	return fx
}

func identity(t *testing.T, path string) (uint64, uint64) {
	t.Helper()
	info, err := os.Lstat(path)
	must(t, err)
	stat := info.Sys().(*syscall.Stat_t)
	return uint64(stat.Dev), uint64(stat.Ino)
}

// write puts one file below the fixture's root.
func (fx *fixture) write(t *testing.T, relative, content string) string {
	t.Helper()
	path := filepath.Join(fx.root, relative)
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, []byte(content), 0600))
	return path
}

// peer is one end of a framed wire: the desktop's private pipes, or the
// connector's socket.
type peer struct {
	t         *testing.T
	send      io.Writer
	responses chan wire.Response
	pending   map[string]wire.Response
	ctx       *wire.Context
	count     int
}

func newPeer(t *testing.T, send io.Writer, receive io.Reader) *peer {
	p := &peer{
		t:         t,
		send:      send,
		responses: make(chan wire.Response, 64),
		pending:   map[string]wire.Response{},
	}
	go func() {
		defer close(p.responses)
		for {
			raw, err := ipc.ReadFrame(receive)
			if err != nil {
				return
			}
			var response wire.Response
			if json.Unmarshal(raw, &response) != nil {
				return
			}
			p.responses <- response
		}
	}()
	return p
}

// start sends one request and returns its ID; operation is the effect's
// identity, empty for a read.
func (p *peer) start(method string, body any, operation string) string {
	p.t.Helper()
	p.count++
	id := "desktop-call:c0000000-0000-4000-8000-000000000001:" + strconv.Itoa(p.count)
	raw, err := json.Marshal(body)
	must(p.t, err)
	request := wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  method,
		Params: wire.Call{
			Context: p.ctx,
			Body:    raw,
		},
	}
	if operation != "" {
		request.Params.OperationId = &operation
	}
	data, err := json.Marshal(request)
	must(p.t, err)
	wrote := make(chan error, 1)
	go func() { wrote <- ipc.WriteFrame(p.send, data) }()
	select {
	case err := <-wrote:
		must(p.t, err)
	case <-time.After(answerBound):
		p.t.Fatalf("%s: write blocked", method)
	}
	return id
}

func (p *peer) await(id string) wire.Response {
	p.t.Helper()
	deadline := time.After(answerBound)
	for {
		if response, ok := p.pending[id]; ok {
			delete(p.pending, id)
			return response
		}
		select {
		case response, ok := <-p.responses:
			if !ok {
				p.t.Fatal("the wire ended before the answer")
			}
			if response.Id == nil {
				p.t.Fatalf("uncorrelated reply: %+v", response.Error)
			}
			p.pending[*response.Id] = response
		case <-deadline:
			p.t.Fatal("the answer is unknown")
		}
	}
}

// outcome is that of a request that was started; a protocol error is a
// failure.
func (p *peer) outcome(id string) wire.Outcome {
	p.t.Helper()
	response := p.await(id)
	if response.Error != nil || response.Result == nil {
		p.t.Fatalf("protocol error %+v", response.Error)
	}
	return *response.Result
}

// call answers the outcome of one request; a protocol error is a failure.
func (p *peer) call(method string, body any, operation string) wire.Outcome {
	p.t.Helper()
	response := p.await(p.start(method, body, operation))
	if response.Error != nil || response.Result == nil {
		p.t.Fatalf("%s: protocol error %+v", method, response.Error)
	}
	return *response.Result
}

func (p *peer) ok(method string, body any, operation string) wire.Outcome {
	p.t.Helper()
	outcome := p.call(method, body, operation)
	if outcome.Status != "ok" {
		p.t.Fatalf("%s: %s %s", method, outcome.Status, value(outcome.Code))
	}
	return outcome
}

// refused asks and requires that nothing was given. A method the peer does not
// serve answers with a protocol error, which gives nothing either.
func (p *peer) refused(method string, body any, operation string) string {
	p.t.Helper()
	response := p.await(p.start(method, body, operation))
	if response.Result == nil {
		if response.Error == nil {
			p.t.Fatalf("%s: empty reply", method)
		}
		return response.Error.Message
	}
	if response.Result.Status == "ok" {
		p.t.Fatalf("%s was served: %s", method, response.Result.Data)
	}
	return value(response.Result.Code)
}

// data is the typed body of a successful outcome, checked against its wire
// shape.
func data[T any](t *testing.T, shape string, outcome wire.Outcome) T {
	t.Helper()
	var out T
	if err := wire.Validate(shape, outcome.Data); err != nil {
		t.Fatalf("%s: %v: %s %s %s", shape, err, outcome.Status, value(outcome.Code), outcome.Data)
	}
	must(t, json.Unmarshal(outcome.Data, &out))
	return out
}

// engine is one running farol process as the desktop holds it.
type engine struct {
	*peer
	fx       *fixture
	identity wire.Identity
	lifetime string
	command  *exec.Cmd
	input    io.WriteCloser
	output   io.Closer // the desktop's end of the engine's answers
	stderr   *bytes.Buffer
	exited   chan struct{}
	exit     error
	ended    bool
	// fresh: the desktop could only ask for a fresh session.
	fresh bool
	// pushes counts what the desktop told this engine of itself.
	pushes int
	// recovered: the desktop asked this engine for its recovery.
	recovered bool
	// asks counts what a case asked this engine again.
	asks int
	// recovery is the key change the engine says it can still settle, which the
	// window names when the owner connects again.
	recovery *wire.ComputerCustodyRecovery
}

// serve is the command of a desktop over this state directory. The first run
// creates the profile's stores; after a retired engine the desktop confirms its
// drain, and after any other end it can only ask for a
// fresh session. Nothing of the test's environment reaches the engine.
func (fx *fixture) serve(lifetime string) *exec.Cmd {
	flags := []string{}
	switch fx.before {
	case retired:
		flags = []string{"--previous-host-drain-confirmed"}
	case dirty:
		flags = []string{"--startup-mode", "fresh"}
	}
	arguments := []string{"serve", "--state-directory", fx.state,
		"--owner", ownerID, "--computer", computerID, "--home", fx.home,
		"--host-lifetime", lifetime, "--child-launch", lifetime + "-1"}
	command := exec.Command(binary, append(arguments, flags...)...)
	command.Env = append([]string{"HOME=" + fx.home, "PATH=/usr/bin:/bin"}, engineEnvironment...)
	command.Dir = fx.home
	return command
}

// start launches serve and completes the handshake.
func (fx *fixture) start(t *testing.T) *engine {
	t.Helper()
	e := fx.launch(t)
	e.hello(t)
	return e
}

// launch starts serve and asks it nothing yet: a start that waits for the
// engine before it answers only once that one is gone.
func (fx *fixture) launch(t *testing.T) *engine {
	t.Helper()
	e := &engine{
		fx:     fx,
		stderr: &bytes.Buffer{},
		exited: make(chan struct{}),
	}
	lifetime := "host-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	e.lifetime = lifetime
	e.command = fx.serve(lifetime)
	e.fresh, fx.before = fx.before == dirty, dirty
	e.command.Stderr = e.stderr
	input, err := e.command.StdinPipe()
	must(t, err)
	receive, send, err := os.Pipe()
	must(t, err)
	e.command.Stdout = send
	begun := func() {}
	if fx.wrap != nil {
		begun = fx.wrap(t, e.command)
	}
	starter := fx.starter
	if starter == nil {
		starter = watched
	}
	starter(t, e)
	begun()
	must(t, send.Close())
	e.input = input
	e.peer, e.output = newPeer(t, input, receive), receive
	t.Cleanup(func() {
		// Also when ending it fails: why an engine left is in its standard error.
		defer func() {
			select {
			case <-e.exited:
				if t.Failed() {
					t.Logf("engine ended with %v, stderr: %s", e.exit, e.stderr)
				}
			default:
			}
		}()
		defer receive.Close()
		if !e.ended {
			e.end(t)
		}
	})
	return e
}

// watched starts an engine's process and waits for it to leave.
func watched(t *testing.T, e *engine) {
	t.Helper()
	must(t, e.command.Start())
	go func() { e.exit = e.command.Wait(); close(e.exited) }()
}

func greeting() wire.Handshake {
	return wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       buildID,
		ProfileId:     profileID,
	}
}

// hello completes the handshake of a launched engine.
func (e *engine) hello(t *testing.T) {
	t.Helper()
	e.greeted(t, e.ok("core.handshake", greeting(), ""))
}

func (e *engine) greeted(t *testing.T, hello wire.Outcome) {
	t.Helper()
	e.ctx = &hello.Context
	e.identity = data[wire.Identity](t, "Identity", hello)
}

// stop is the desktop's graceful Quit: the retirement of this run and its
// acknowledgement, the closing flush of the log, the end of the pipe, and the
// record of the exit that a second farol process writes for the successor.
func (e *engine) stop(t *testing.T) {
	t.Helper()
	e.peer.t = t
	handoff := "handoff-" + e.ctx.BackendGeneration
	prepared := data[wire.CoreRetirementPrepared](t, "CoreRetirementPrepared",
		e.ok("core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: handoff}, "retire-"+handoff))
	e.leave(t, prepared)
}

// leave is the rest of that Quit, once the retirement was prepared.
func (e *engine) leave(t *testing.T, prepared wire.CoreRetirementPrepared) {
	t.Helper()
	handoff := prepared.HandoffId
	acknowledged := data[wire.CoreRetirementAcknowledged](t, "CoreRetirementAcknowledged",
		e.ok("core.retirement.ack", wire.CoreRetirementACK{
			HandoffId:     handoff,
			ReceiptDigest: prepared.ReceiptDigest,
		}, "ack-"+handoff))
	e.end(t)
	if t.Failed() {
		t.Fatal("no clean exit to record")
	}
	e.record(t, acknowledged)
	e.fx.before = retired
}

// record is the desktop's terminal recorder: the exit goes to standard input,
// the one reply line comes back and is confirmed on descriptor 3.
func (e *engine) record(t *testing.T, acknowledged wire.CoreRetirementAcknowledged) {
	t.Helper()
	observation, err := json.Marshal(wire.CoreTerminalObservation{
		HandoffId:         acknowledged.HandoffId,
		ReceiptDigest:     acknowledged.ReceiptDigest,
		AckDigest:         acknowledged.AckDigest,
		BackendGeneration: e.ctx.BackendGeneration,
		HostLifetimeId:    e.lifetime,
		ChildLaunchId:     e.lifetime + "-1",
		ExitCode:          "0",
	})
	must(t, err)
	receive, confirm, err := os.Pipe()
	must(t, err)
	defer confirm.Close()
	ctx, cancel := context.WithTimeout(context.Background(), answerBound)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "record-native-terminal", "--profile", profileID, "--profile-root", e.fx.profile,
		"--profile-device", strconv.FormatUint(e.fx.device, 10), "--profile-inode", strconv.FormatUint(e.fx.inode, 10), "--receipt-fd=3")
	command.Env = e.command.Env
	command.Stdin = bytes.NewReader(observation)
	command.ExtraFiles = []*os.File{receive}
	var diagnostics bytes.Buffer
	command.Stderr = &diagnostics
	reply, err := command.StdoutPipe()
	must(t, err)
	began := time.Now()
	must(t, command.Start())
	must(t, receive.Close())
	line, err := io.ReadAll(reply)
	must(t, err)
	_, err = confirm.Write(line)
	must(t, err)
	must(t, confirm.Close())
	if err := command.Wait(); err != nil {
		// The recorder gives itself two seconds: the time tells a slow machine from a refusal.
		t.Fatalf("the exit was not recorded after %s: %v %s", time.Since(began), err, diagnostics.String())
	}
}

// end closes the pipe after the log's closing flush; the engine must leave by
// itself, and cleanly. Without a retirement it is a host that only went away.
func (e *engine) end(t *testing.T) {
	t.Helper()
	e.ended = true
	e.peer.t = t
	// Set before the flush, which may end the test: the pipe still closes and
	// the engine is waited for, or killed. Its standard error is read only once
	// the exit was received.
	defer func() {
		_ = e.input.Close()
		select {
		case <-e.exited:
			if e.exit != nil {
				t.Errorf("the engine ended with %v: %s", e.exit, e.stderr)
			}
			return
		case <-time.After(answerBound):
			_ = e.command.Process.Kill()
		}
		select {
		case <-e.exited:
			t.Errorf("the engine did not stop: %s", e.stderr)
		case <-time.After(answerBound):
			t.Error("the engine did not stop and was not reaped")
		}
	}()
	select {
	case <-e.exited:
	default:
		if !t.Failed() {
			closing := true
			e.call("operation.log.flush", wire.OperationLogFlushRequest{
				Writer:  "desktop",
				Closing: &closing,
			}, "")
		}
	}
}

// kill ends the engine with SIGKILL: no handler, no flush.
func (e *engine) kill(t *testing.T) {
	t.Helper()
	e.ended = true
	must(t, e.command.Process.Kill())
	select {
	case <-e.exited:
	case <-time.After(answerBound):
		t.Fatal("the killed engine was not reaped")
	}
	_ = e.input.Close()
}

// publish publishes the served settings document and returns it.
func (e *engine) publish(operation string) (wire.SettingsDocumentState, []byte) {
	e.t.Helper()
	return e.document(e.ok("computer.settings.document.publish", wire.Empty{}, operation))
}

// change makes one change of the settings document.
func (e *engine) change(operation, kind string, input any) (wire.SettingsDocumentState, []byte) {
	e.t.Helper()
	raw, err := json.Marshal(input)
	must(e.t, err)
	return e.document(e.ok("computer.settings.document.change", wire.SettingsDocumentChange{
		Kind:  kind,
		Now:   time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Input: string(raw),
	}, operation))
}

func (e *engine) document(outcome wire.Outcome) (wire.SettingsDocumentState, []byte) {
	e.t.Helper()
	answer := data[wire.SettingsDocumentAnswer](e.t, "SettingsDocumentAnswer", outcome)
	if answer.Status != "done" || answer.State.Document == nil {
		e.t.Fatalf("settings document: %s %v %v", answer.Status, value(answer.Code), value(answer.State.Error))
	}
	document, err := base64.StdEncoding.DecodeString(*answer.State.Document)
	must(e.t, err)
	return answer.State, document
}

// authority makes one change of the authority, as the owner's command does.
func (e *engine) authority(operation string, change wire.ComputerAuthorityChange) wire.ComputerAuthorityChanged {
	e.t.Helper()
	made := e.changed(e.ok("computer.authority.change", change, operation))
	if made.Status != "done" {
		e.t.Fatalf("%s: %s %s", operation, made.Status, value(made.Code))
	}
	return made
}

// approve adds folder through the authority, which is the owner's consent, and
// returns the publication it is served under. The engine names the folder.
func (e *engine) approve(folder, access string, excluded ...string) wire.ComputerAuthorityPublication {
	e.t.Helper()
	device, inode := identity(e.t, folder)
	e.push(e.fx.standIn(e.t), false)
	root, label := folder, "Project"
	made := e.authority("approve", wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace","access":"` + access + `"}`,
		Add: &wire.ComputerAuthorityAdd{
			Access: &access,
			Picked: &wire.FolderPicked{
				Answer: "chosen",
				Root:   &root,
				Label:  &label,
				Identity: &wire.FolderRootIdentity{
					Device: strconv.FormatUint(device, 10),
					Inode:  strconv.FormatUint(inode, 10),
				},
			},
		}})
	e.fx.folder = value(made.WorkspaceId)
	if len(excluded) > 0 {
		paths := []string{}
		for _, relative := range excluded {
			paths = append(paths, filepath.Join(folder, relative))
		}
		input, err := json.Marshal(map[string]any{
			"workspaceId":   e.fx.folder,
			"excludedPaths": paths,
		})
		must(e.t, err)
		made = e.authority("exclude", wire.ComputerAuthorityChange{Command: `{"kind":"computer.update-exclusions","workspaceId":"` + e.fx.folder + `"}`,
			Change: &wire.SettingsDocumentChange{
				Kind:  "exclude",
				Now:   "2026-12-23T00:00:00.000Z",
				Input: string(input),
			}})
	}
	if made.State.Served != "granted" || made.State.Publication == nil {
		e.t.Fatalf("the approval was not published: %s %+v", made.State.Served, made.State.Publication)
	}
	return *made.State.Publication
}

// connector is one open session of the connector: what its launch file says and
// the socket the MCP adapter speaks on.
type connector struct {
	*peer
	identity wire.Identity
	opened   wire.ComputerConnectorOpened
	folder   string
	stream   net.Conn
	calls    int
}

// markers are the launch root's members: one that left has none.
func (fx *fixture) markers(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(fx.state, "secure-mcp-connector", "computer-authority", "mcp-lifecycle", "active-*"))
	must(t, err)
	return found
}

// connect starts the connector as the owner's first Connect does and joins it.
func (e *engine) connect() *connector {
	e.t.Helper()
	client := e.fx.standIn(e.t)
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	return e.joins()
}

// reconnect starts the saved connector in a later run and joins it.
func (e *engine) reconnect() *connector {
	e.t.Helper()
	e.push(e.fx.standIn(e.t), false)
	if got := e.starts("start", "reconnect"); got != "done" {
		e.t.Fatal("the start of a later run:", got)
	}
	return e.joins()
}

// joins attaches to the connector that runs as the MCP process does: the launch
// file its client was given names the socket, and its digest is the member's.
func (e *engine) joins() *connector {
	e.t.Helper()
	c, member := e.attaches()
	c.ok("computer.member.join", wire.ComputerMemberJoin{Digest: member}, "")
	return c
}

// attaches is a connection that has shaken hands and not joined, with the digest
// it joins under.
func (e *engine) attaches() (*connector, string) {
	e.t.Helper()
	contracts := e.fx.contracts(e.t)
	if len(contracts) == 0 {
		e.t.Fatal("the client was given no launch file")
	}
	raw, err := os.ReadFile(contracts[len(contracts)-1])
	must(e.t, err)
	var launch struct {
		Opened json.RawMessage
	}
	must(e.t, json.Unmarshal(raw, &launch))
	must(e.t, wire.Validate("ComputerConnectorOpened", launch.Opened))
	var opened wire.ComputerConnectorOpened
	must(e.t, json.Unmarshal(launch.Opened, &opened))
	if seen := e.session(""); seen != opened.Endpoint.Binding {
		e.t.Fatalf("the window sees %+v, the client was given %+v", seen, opened.Endpoint.Binding)
	}
	stream, err := net.Dial("unix", opened.Endpoint.SocketPath)
	must(e.t, err)
	e.t.Cleanup(func() { _ = stream.Close() })
	// The hello is read on this goroutine; the peer bounds what follows.
	must(e.t, stream.SetDeadline(time.Now().Add(answerBound)))
	hello, err := json.Marshal(wire.ComputerConnectorHello{
		Binding: opened.Endpoint.Binding,
		Token:   opened.Endpoint.Token,
	})
	must(e.t, err)
	must(e.t, ipc.WriteFrame(stream, hello))
	reply, err := ipc.ReadFrame(stream)
	must(e.t, err)
	var binding wire.ComputerConnectorBinding
	must(e.t, json.Unmarshal(reply, &binding))
	if binding != opened.Endpoint.Binding {
		e.t.Fatalf("the socket answered another binding: %+v", binding)
	}
	must(e.t, stream.SetDeadline(time.Time{}))
	c := &connector{
		peer:   newPeer(e.t, stream, stream),
		opened: opened,
		folder: e.fx.folder,
		stream: stream,
	}
	shake := c.ok("core.handshake", wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       binding.BuildId,
		ProfileId:     binding.ProfileId,
	}, "")
	c.ctx = &shake.Context
	c.identity = data[wire.Identity](e.t, "Identity", shake)
	// Nothing is served before the connection has joined.
	if code := c.refused("computer.workspace.catalogue", c.target(nil), ""); code != "COMPUTER_MCP_MEMBER_UNJOINED" {
		e.t.Fatalf("a call before the join: %q", code)
	}
	return c, digest(string(raw))
}

// callID names the next tool call.
func (c *connector) callID() string {
	c.calls++
	return "call-" + strconv.Itoa(c.calls)
}

// target is the execution's identity on a workspace call, which the read
// requests carry flattened.
func (c *connector) target(extra map[string]any) map[string]any {
	execution := c.opened.Execution
	body := map[string]any{
		"ownerId":       execution.OwnerId,
		"sessionId":     execution.SessionId,
		"taskId":        execution.TaskId,
		"taskEpoch":     execution.TaskEpoch,
		"participantId": execution.ParticipantId,
		"turnId":        execution.TurnId,
		"generation":    execution.Generation,
		"callId":        c.callID(),
	}
	for key, value := range extra {
		body[key] = value
	}
	return body
}

// discover is the catalogue and the folder's own bootstrap, which a tool caller
// asks before it reads.
func (c *connector) discover() {
	c.t.Helper()
	c.ok("computer.workspace.catalogue", c.target(nil), "")
	c.ok("computer.workspace.bootstrap", c.target(map[string]any{
		"workspaceId":       c.folder,
		"relativeDirectory": ".",
	}), "")
}

func (c *connector) read(relative string) wire.ComputerReadResponse {
	c.t.Helper()
	return data[wire.ComputerReadResponse](c.t, "ComputerReadResponse",
		c.ok("computer.workspace.read", c.target(map[string]any{
			"workspaceId":  c.folder,
			"relativePath": relative,
		}), ""))
}

// edit is one exact-hash replacement.
func (c *connector) edit(relative, digest, old, replacement string) wire.ComputerConnectorEdit {
	return wire.ComputerConnectorEdit{
		Execution:      c.opened.Execution,
		CallId:         c.callID(),
		WorkspaceId:    c.folder,
		RelativePath:   relative,
		ExpectedSHA256: digest,
		Edits:          []wire.ComputerTextEdit{{OldText: old, NewText: replacement}},
	}
}

// receipt reads what became of an earlier operation.
func (c *connector) receipt(operation, relative string) wire.Outcome {
	c.t.Helper()
	return c.call("computer.workspace.mutation.read", wire.ComputerConnectorMutationRead{
		Execution:    c.opened.Execution,
		CallId:       c.callID(),
		OperationId:  operation,
		WorkspaceId:  c.folder,
		RelativePath: relative,
	}, "")
}

// close is the owner's Stop of the connector.
func (e *engine) close(c *connector, operation string) {
	e.t.Helper()
	// The MCP process leaves at its normal end.
	c.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	stopped := data[wire.ComputerConnectorStopped](e.t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, operation))
	if stopped.Status != "done" {
		e.t.Fatalf("stop: %s %s", stopped.Status, value(stopped.Code))
	}
}

// absent requires that no file below the engine's own directories holds any of
// the texts.
func (fx *fixture) absent(t *testing.T, texts ...string) {
	t.Helper()
	for _, directory := range []string{fx.profile, fx.state, fx.home} {
		must(t, filepath.WalkDir(directory, func(path string, entry os.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, text := range texts {
				if bytes.Contains(content, []byte(text)) {
					t.Errorf("%s holds file contents %q", path, text)
				}
			}
			return nil
		}))
	}
}

func content(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	must(t, err)
	if string(got) != want {
		t.Fatalf("%s holds %q, want %q", path, got, want)
	}
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
