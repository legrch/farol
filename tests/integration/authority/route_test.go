//go:build darwin || linux

// The approval of a Codex Task route from end to end: the real operation, probe,
// proxy client and Git checks over the real owners of the settings. Codex is a
// script beside a generated schema, and what runs behind its socket is this test.
// Nothing here is evidence of a real Codex.
package authority_test

import (
	"bufio"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	routeapi "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/peers/model"
	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	policyapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/git"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
	routepeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/route"
)

var (
	taskModels = policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"codex"}})
	models     = model.New(policyapi.New(policy.New(policy.Deps{Policy: taskModels})))
)

// approving is one owner with a folder, a project beside it in the same
// repository, and a verified Codex that has the project.
type approving struct {
	*around
	t                     *testing.T
	root, folder, project string
	executable, home      string
	folderID, projectID   string
	contract              *routeapi.Server
	routes                *route.Service
	mu                    sync.Mutex
	methods               []string
	read, listing         func()
}

func approves(t *testing.T) *approving {
	t.Helper()
	made, err := os.MkdirTemp("/tmp", "farol-approve-")
	must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(made) })
	root, err := filepath.EvalSymlinks(made)
	must(t, err)
	a := &approving{around: composed(t), t: t, root: root, folder: filepath.Join(root, "writer"), project: filepath.Join(root, "project"),
		executable: filepath.Join(root, "codex"), home: filepath.Join(root, "home"), projectID: id("03")}
	a.repository()
	a.install()
	a.listen()
	a.configure()
	a.contract = routeapi.New(a.saved, a.changes)
	a.routes = route.New(route.Deps{Settings: reading{routepeer.Client{Contract: a.contract}, a}, Decoder: settingsclient.JSONDecoder{}, Models: taskModels,
		Folders: git.Client{}, Probe: probe.New(filepath.Join(root, "scratch")), Connections: codexclient.NewConnections(filepath.Join(root, "scratch")),
		Home: a.home, Now: time.Now, WithTimeout: context.WithTimeout})
	return a
}

func (a *approving) write(path, text string, mode os.FileMode) {
	a.t.Helper()
	must(a.t, os.MkdirAll(filepath.Dir(path), 0o700))
	// No child that is being started may hold an executable open for writing.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	must(a.t, os.WriteFile(path, []byte(text), mode))
}

// repository is a project whose linked worktree is the approved folder.
func (a *approving) repository() {
	gitDir := filepath.Join(a.project, ".git")
	must(a.t, os.MkdirAll(filepath.Join(gitDir, "objects"), 0o700))
	must(a.t, os.MkdirAll(filepath.Join(gitDir, "refs"), 0o700))
	a.write(filepath.Join(gitDir, "HEAD"), "ref: refs/heads/unborn\n", 0o600)
	a.write(filepath.Join(a.folder, ".git"), "gitdir: "+gitDir+"/worktrees/writer\n", 0o600)
	a.write(filepath.Join(gitDir, "worktrees/writer/commondir"), "../..\n", 0o600)
	a.write(filepath.Join(gitDir, "worktrees/writer/gitdir"), a.folder+"/.git\n", 0o600)
	a.write(filepath.Join(gitDir, "worktrees/writer/HEAD"), "ref: refs/heads/unborn\n", 0o600)
}

func (a *approving) install() {
	a.t.Helper()
	raw, err := os.ReadFile("../../../apps/engine/modules/task/infra/clients/probe/testdata/schema.json")
	must(a.t, err)
	var schema map[string]json.RawMessage
	must(a.t, json.Unmarshal(raw, &schema))
	for name, text := range schema {
		a.write(filepath.Join(a.root, "schema", name), string(text), 0o600)
	}
	proxy := filepath.Join(a.root, "proxy")
	build := exec.Command("go", "build", "-trimpath", "-o", proxy, "./tests/fixtures/codex-proxy")
	build.Dir = "../../.."
	if out, err := build.CombinedOutput(); err != nil {
		a.t.Fatal(err, string(out))
	}
	a.write(a.executable, fmt.Sprintf(`#!/bin/sh
echo "$1 $2" >> '%[1]s/started'
case "$*" in
--version) echo "codex-cli 0.153.4" ;;
"app-server generate-json-schema --experimental --out "*) cp -R '%[1]s/schema' "$5" ;;
*) exec '%[1]s/proxy' "$@" ;;
esac
`, a.root), 0o700)
}

// listen answers what the operation may ask. Anything else ends the connection,
// and is seen in the methods.
func (a *approving) listen() {
	a.t.Helper()
	path := codex.ControlSocket(a.home)
	must(a.t, os.MkdirAll(filepath.Dir(path), 0o700))
	listener, err := net.Listen("unix", path)
	must(a.t, err)
	must(a.t, os.Chmod(path, 0o600))
	var serving sync.WaitGroup
	serving.Go(func() {
		for {
			stream, err := listener.Accept()
			if err != nil {
				return
			}
			serving.Go(func() { defer stream.Close(); a.serve(stream) })
		}
	})
	a.t.Cleanup(func() { _ = listener.Close(); serving.Wait() })
}

func (a *approving) serve(stream net.Conn) {
	reader := bufio.NewReader(stream)
	r, err := http.ReadRequest(reader)
	if err != nil {
		return
	}
	accept := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	_, _ = fmt.Fprintf(stream, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(accept[:]))
	for {
		raw, err := frame(reader)
		if err != nil {
			return
		}
		var message struct {
			ID     json.RawMessage
			Method string
		}
		if json.Unmarshal(raw, &message) != nil {
			return
		}
		a.mu.Lock()
		a.methods = append(a.methods, message.Method)
		a.mu.Unlock()
		var result any
		switch message.Method {
		case "initialized":
			continue
		case "initialize":
			result = map[string]any{"codexHome": a.home, "platformFamily": "unix", "platformOs": "macos", "userAgent": "stand-in"}
		case "project/list":
			if a.listing != nil {
				a.listing()
			}
			result = map[string]any{"data": []any{map[string]any{"id": a.projectID, "roots": []any{map[string]any{"path": a.project}}}}, "nextCursor": nil}
		case "thread/read":
			result = map[string]any{"thread": map[string]any{"id": id("04"), "projectId": a.projectID, "cwd": a.folder}}
		default:
			return
		}
		reply, _ := json.Marshal(map[string]any{"id": message.ID, "result": result})
		_, _ = stream.Write(append(binary.BigEndian.AppendUint16([]byte{0x81, 126}, uint16(len(reply))), reply...))
	}
}

// frame reads one masked message of a client.
func frame(reader io.Reader) ([]byte, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(reader, head); err != nil {
		return nil, err
	}
	size := int(head[1] & 127)
	if size > 125 {
		long := make([]byte, 2)
		if _, err := io.ReadFull(reader, long); err != nil || size != 126 {
			return nil, io.ErrUnexpectedEOF
		}
		size = int(binary.BigEndian.Uint16(long))
	}
	body := make([]byte, 4+size)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, err
	}
	for i := range size {
		body[4+i] ^= body[i%4]
	}
	return body[4:], nil
}

func object(t *testing.T, value any) *document.Object {
	t.Helper()
	raw, err := json.Marshal(value)
	must(t, err)
	decoded, err := document.Decode(raw)
	must(t, err)
	made, _ := decoded.(*document.Object)
	return made
}

// configure saves the folder and, as its check does, the Codex that was proven.
func (a *approving) configure() {
	a.t.Helper()
	ctx := context.Background()
	raw, err := os.ReadFile(a.executable)
	must(a.t, err)
	sum := sha256.Sum256(raw)
	proved, err := probe.New(filepath.Join(a.root, "scratch")).Probe(ctx, codex.Selected{Path: a.executable, SHA256: hex.EncodeToString(sum[:])})
	must(a.t, err)
	of := func(status map[string]any) map[string]any {
		status["executablePath"], status["executableSha256"], status["baseSchemaSha256"], status["status"] = proved.Path, proved.SHA256, proved.SchemaSHA256, "supported"
		return status
	}
	evidence := object(a.t, map[string]any{
		"handoff":  of(map[string]any{"contract": map[string]any{"version": proved.Version, "protocol": proved.Protocol, "schemaSha256": proved.Handoff.SchemaSHA256, "projectBoundCreateStatus": true}}),
		"followup": of(map[string]any{"contract": map[string]any{"kind": codex.FollowupKind, "protocol": proved.Protocol, "baseSchemaSha256": proved.Handoff.SchemaSHA256, "schemaSha256": proved.Followup.SchemaSHA256}})})
	var stat syscall.Stat_t
	must(a.t, syscall.Lstat(a.folder, &stat))
	a.edit(func(d *document.Object) (*document.Object, error) {
		folder, _ := d.List("computer.workspaces")[0].(*document.Object)
		a.folderID = folder.Text("workspaceId")
		folder = folder.With("root", a.folder).With("gitHistoryApproved", true).
			With("rootIdentity", object(a.t, map[string]any{"device": strconv.FormatUint(uint64(stat.Dev), 10), "inode": strconv.FormatUint(stat.Ino, 10)})).
			With("gitMetadata", object(a.t, map[string]any{"gitDirectory": a.project + "/.git/worktrees/writer", "commonDirectory": a.project + "/.git"}))
		if folder.At("accessCheck") != nil {
			folder = folder.With("accessCheck", nil)
		}
		return d.With("revision", d.Count("revision")+1).With("computer.workspaces", []any{folder}).With("tasks", object(a.t, map[string]any{"defaultHarness": "codex",
			"harnesses": map[string]any{"codex": map[string]any{"defaultModel": "main", "models": map[string]any{"main": map[string]any{"model": "fixture-model"}}}}})), nil
	})
	a.edit(settings.RecordHost(settings.Host{ExecutablePath: proved.Path, ExecutableSHA256: proved.SHA256, Version: proved.Version, Protocol: proved.Protocol,
		SchemaSHA256: proved.SchemaSHA256, BuildID: buildID, TaskSource: evidence, SelectedPath: proved.Path}, "2026-12-27T10:00:00.000Z"))
}

func (a *approving) edit(change settings.Change) {
	a.t.Helper()
	made := a.saved.Change(context.Background(), request.Change{Edit: change})
	if made.Status != settingscap.Done {
		a.t.Fatal("the settings were not changed: ", made)
	}
}

func (a *approving) approve() *route.ApproveResult {
	a.t.Helper()
	got, err := a.routes.Approve(context.Background(), route.ApproveCommand{Choice: codex.Choice{WorkspaceID: a.folderID, ProjectID: a.projectID, ThreadID: id("04"), Sandbox: codex.ReadOnly}})
	must(a.t, err)
	return got
}

// source is what a Task would be started over now.
func (a *approving) source() *source.ResolveResult {
	a.t.Helper()
	facts, err := a.contract.Facts(context.Background())
	must(a.t, err)
	got, err := source.New(settingsclient.JSONDecoder{}, taskModels).Resolve(context.Background(), source.ResolveQuery{Settings: facts.Settings, NowMillis: time.Now().UnixMilli()})
	must(a.t, err)
	return got
}

func TestAnApprovedRouteIsATaskSourceUntilItIsRevoked(t *testing.T) {
	a := approves(t)
	if before := a.source(); before.Status != source.Absent {
		t.Fatal("before: ", before.Status)
	}
	for range 2 {
		got := a.approve()
		if got.Outcome != (route.Outcome{Status: route.Done}) || got.ProjectRoot != a.project {
			t.Fatalf("%+v", got)
		}
		if now := a.source(); now.Status != source.Available {
			t.Fatalf("approved: %+v", now)
		}
	}
	saved := a.records.Current(context.Background()).At("nativeHosts.taskRoute")
	if saved.Text("projectRoot") != a.project || saved.Text("projectId") != a.projectID || saved.Text("observeThreadId") != id("04") || saved.Text("gitCommonDirectory") != a.project+"/.git" ||
		saved.Text("socketPath") != codex.ControlSocket(a.home) || saved.Text("expectedCodexHome") != a.home || saved.Text("execution.sandbox") != "read-only" || saved.Text("execution.approvalPolicy") != "on-request" {
		t.Error(string(document.Compact(saved)))
	}
	for range 2 {
		if got, err := a.routes.Revoke(context.Background(), route.RevokeCommand{}); err != nil || got.Outcome != (route.Outcome{Status: route.Done}) {
			t.Fatal(got, err)
		}
		if after := a.source(); after.Status != source.Absent {
			t.Fatal("after: ", after.Status)
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, method := range a.methods {
		if method != "initialize" && method != "initialized" && method != "project/list" && method != "thread/read" {
			t.Error("Codex was asked ", method)
		}
	}
	if left, _ := os.ReadDir(filepath.Join(a.root, "scratch")); len(left) != 0 {
		t.Error("left behind: ", left)
	}
}

func TestExcludedFolderRefusesTheRouteBeforeAnyProviderCall(t *testing.T) {
	a := approves(t)
	a.edit(func(d *document.Object) (*document.Object, error) {
		folder := d.List("computer.workspaces")[0].(*document.Object)
		folder = folder.With("excludedPaths", []any{a.folder + "/customers"})
		return d.With("revision", d.Count("revision")+1).With("computer.workspaces", []any{folder}), nil
	})
	// Fixture setup checked the executable. Approval must not start it again.
	started := filepath.Join(a.root, "started")
	before, err := os.ReadFile(started)
	must(t, err)
	want := route.Outcome{Status: route.Refused, Code: codex.RouteRefused, Detail: `This agent cannot keep the excluded folder "customers" private.`}
	if got := a.approve(); got.Outcome != want {
		t.Fatal(got)
	}
	after, err := os.ReadFile(started)
	must(t, err)
	if string(before) != string(after) || a.records.Current(context.Background()).At("nativeHosts.taskRoute") != nil {
		t.Fatal("an excluded project reached the provider or saved a route")
	}
}

func TestWhatChangedWhileCodexWasAskedIsNeverApproved(t *testing.T) {
	moved := func(key string) func(*approving) {
		return func(a *approving) {
			a.edit(func(d *document.Object) (*document.Object, error) {
				return d.With("revision", d.Count("revision")+1).With(key, d.Count(key)+1), nil
			})
		}
	}
	for name, row := range map[string]struct {
		change func(*approving)
		want   route.Outcome
	}{
		"the revision": {func(a *approving) {
			a.edit(func(d *document.Object) (*document.Object, error) {
				return d.With("revision", d.Count("revision")+1).With("computer.name", "Another name"), nil
			})
		}, route.Outcome{Status: route.Refused, Code: codex.InputInvalid}},
		"the folders": {moved("computer.generation"), route.Outcome{Status: route.Refused, Code: codex.InputInvalid}},
		"the host":    {moved("nativeHosts.generation"), route.Outcome{Status: route.Refused, Code: codex.InputInvalid}},
		"the executable": {func(a *approving) { a.write(a.executable, "#!/bin/sh\nexit 1\n", 0o700) },
			route.Outcome{Status: route.Refused, Code: codex.RouteUnavailable}},
		"a replacement folder with the same Git history": {func(a *approving) {
			must(a.t, os.Rename(a.folder, a.folder+".old"))
			a.repository()
		}, route.Outcome{Status: route.Refused, Code: codex.RouteRefused, Detail: codex.WorkspaceIdentity}},
		"the approved folder": {func(a *approving) {
			must(a.t, os.Rename(a.folder, a.folder+".old"))
			must(a.t, os.Symlink(a.folder+".old", a.folder))
		}, route.Outcome{Status: route.Refused, Code: codex.RouteRefused, Detail: codex.WorkspaceIdentity}},
	} {
		t.Run(name, func(t *testing.T) {
			a := approves(t)
			a.listing = func() { row.change(a) }
			if got := a.approve(); got.Outcome != row.want {
				t.Errorf("%+v", got)
			}
			if saved := a.records.Current(context.Background()).At("nativeHosts.taskRoute"); saved != nil {
				t.Error("saved ", string(document.Compact(saved)))
			}
		})
	}
}
