//go:build darwin || linux

package codex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

const standIn = "FAROL_STAND_IN_PROXY_SOCKET"

// TestStandInProxy is no test: the scripts below run this very binary as the
// proxy, which joins its standard streams to the socket.
func TestStandInProxy(t *testing.T) {
	socket := os.Getenv(standIn)
	if socket == "" {
		t.Skip("run only by a script of these tests")
	}
	stream, err := net.Dial("unix", socket)
	if err != nil {
		os.Exit(69)
	}
	go func() { _, _ = io.Copy(stream, os.Stdin) }()
	_, _ = io.Copy(os.Stdout, stream)
	_ = os.Stdout.Close()
	time.Sleep(10 * time.Second)
	os.Exit(0)
}

// running is a stand-in Codex: a socket that answers what a test says, and the
// executable whose proxy reaches it. No Codex and no network is involved.
type running struct {
	t           *testing.T
	root        string
	host        client.CodexHost
	connections *Connections
	listener    net.Listener
	mu          sync.Mutex
	asked       []string
	// said answers a method: the members of a reply beside its ID, or raw bytes.
	said map[string]func(params map[string]any) any
}

func run(t *testing.T, proxy string) *running {
	t.Helper()
	root, err := os.MkdirTemp(temporaryRoot, "farol-route-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	r := &running{t: t, root: root, connections: NewConnections(filepath.Join(root, "scratch"))}
	r.host = client.CodexHost{Executable: filepath.Join(root, "codex"), Socket: filepath.Join(root, "s"), Home: "/fixture/home"}
	r.said = map[string]func(map[string]any) any{
		"initialize": func(map[string]any) any { return result(identityOf("/fixture/home", "unix", "macos", "stand-in")) },
	}
	r.write(proxy)
	r.listen()
	return r
}

func (r *running) write(proxy string) {
	r.t.Helper()
	if proxy == "" {
		binary, err := os.Executable()
		if err != nil {
			r.t.Fatal(err)
		}
		proxy = fmt.Sprintf(`exec /usr/bin/env %s="$4" '%s' -test.run='^TestStandInProxy$'`, standIn, binary)
	}
	raw := []byte("#!/bin/sh\n" + `[ "$1 $2 $3" = "app-server proxy --sock" ] || exit 64` + "\n" + `echo $$ >> "$0.started"; echo "$4" > "$0.socket"; env > "$0.environment"` + "\n" + proxy + "\n")
	syscall.ForkLock.RLock()
	err := os.WriteFile(r.host.Executable, raw, 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		r.t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	r.host.SHA256 = hex.EncodeToString(sum[:])
}

func (r *running) listen() {
	r.t.Helper()
	listener, err := net.Listen("unix", r.host.Socket)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.Chmod(r.host.Socket, 0o700); err != nil {
		r.t.Fatal(err)
	}
	r.listener = listener
	r.t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			stream, err := listener.Accept()
			if err != nil {
				return
			}
			go r.serve(stream)
		}
	}()
}

func (r *running) serve(stream net.Conn) {
	defer stream.Close()
	reader := bufio.NewReader(stream)
	if fixtureUpgrade(stream, reader, false) != nil {
		return
	}
	for {
		_, raw, err := fixtureRead(reader)
		if err != nil {
			return
		}
		var message struct {
			ID     json.RawMessage
			Method string
			Params map[string]any
			Error  json.RawMessage
		}
		if json.Unmarshal(raw, &message) != nil {
			return
		}
		r.mu.Lock()
		r.asked = append(r.asked, message.Method+string(message.Error))
		answer := r.said[message.Method]
		r.mu.Unlock()
		if message.ID == nil || message.Method == "" {
			continue
		}
		if answer == nil {
			return
		}
		switch reply := answer(message.Params).(type) {
		case nil: // No answer at all.
		case []byte:
			_, _ = stream.Write(reply)
		case []map[string]any:
			for _, each := range reply {
				if _, own := each["id"]; !own && each["method"] == nil {
					each["id"] = message.ID
				}
				raw, _ := json.Marshal(each)
				_ = fixtureSend(stream, 1, raw)
			}
		}
	}
}

func (r *running) seen() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.asked, " ")
}

func result(value any) []map[string]any { return []map[string]any{{"result": value}} }

func identityOf(home, family, system string, agent any) map[string]any {
	return map[string]any{"codexHome": home, "platformFamily": family, "platformOs": system, "userAgent": agent}
}

func (r *running) attach() client.CodexConnection {
	r.t.Helper()
	attached, err := r.connections.Attach(context.Background(), r.host)
	if err != nil {
		r.t.Fatal("attach: ", err)
	}
	r.t.Cleanup(func() { _ = attached.Close() })
	return attached
}

// clean fails while a proxy that was started is alive, or its folder is there.
func (r *running) clean() {
	r.t.Helper()
	raw, err := os.ReadFile(r.host.Executable + ".started")
	if err != nil {
		r.t.Error("nothing was started: ", err)
	}
	for _, line := range strings.Fields(string(raw)) {
		process, _ := strconv.Atoi(line)
		if err := syscall.Kill(process, 0); !errors.Is(err, syscall.ESRCH) {
			r.t.Error("the proxy is still there: ", process, err)
		}
	}
	if names, _ := os.ReadDir(r.connections.scratch); len(names) != 0 {
		r.t.Error("left in the scratch root: ", names)
	}
}

func refusal(err error) domain.Failure {
	var failed *domain.Failure
	if !errors.As(err, &failed) {
		return domain.Failure{Code: fmt.Sprint("another error: ", err)}
	}
	return *failed
}

func TestConnectionOnlyReadsProjectsAndOneThread(t *testing.T) {
	t.Setenv("CODEX_HOME", "/private/profile")
	r := run(t, "")
	r.said["project/list"] = func(params map[string]any) any {
		if params["limit"] != float64(pageSize) {
			t.Error("limit ", params["limit"])
		}
		if params["cursor"] == nil {
			return result(map[string]any{"data": []any{map[string]any{"id": "one", "roots": []any{map[string]any{"path": "/a"}}}}, "nextCursor": "2"})
		}
		return result(map[string]any{"data": []any{map[string]any{"id": "two", "roots": []any{}}}, "nextCursor": nil})
	}
	r.said["thread/read"] = func(params map[string]any) any {
		if !reflect.DeepEqual(params, map[string]any{"threadId": "t", "includeTurns": false}) {
			t.Error("thread/read ", params)
		}
		return result(map[string]any{"thread": map[string]any{"id": "t", "projectId": "one", "cwd": "/a"}})
	}
	attached := r.attach()
	projects, err := attached.Projects(context.Background())
	if err != nil || !reflect.DeepEqual(projects, []domain.Project{{ID: "one", Roots: []string{"/a"}}, {ID: "two"}}) {
		t.Error(projects, err)
	}
	thread, err := attached.Thread(context.Background(), "t")
	if err != nil || thread != (domain.Thread{ID: "t", ProjectID: "one", Directory: "/a"}) {
		t.Error(thread, err)
	}
	if err := attached.Same(context.Background()); err != nil {
		t.Error("the same host: ", err)
	}
	if err := attached.Close(); err != nil || attached.Close() != nil {
		t.Error("close: ", err)
	}
	r.clean()
	if got := r.seen(); got != "initialize initialized project/list project/list thread/read" {
		t.Error("asked ", got)
	}
	environment, _ := os.ReadFile(r.host.Executable + ".environment")
	if strings.Contains(string(environment), "CODEX_HOME") || !strings.Contains(string(environment), "HOME="+r.root+"/scratch/probe-route-") {
		t.Errorf("the proxy inherited an environment: %s", environment)
	}
}

func TestAttachRefusesAnotherSocket(t *testing.T) {
	r := run(t, "")
	at := func(name string) string { return filepath.Join(r.root, name) }
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(os.WriteFile(at("file"), nil, 0o600))
	check(os.Symlink(r.host.Socket, at("alias")))
	check(os.Mkdir(at("closed"), 0o700))
	check(os.Mkdir(at("real"), 0o700))
	check(os.Symlink(at("real"), at("through")))
	for _, name := range []string{"open", "real/s"} {
		listener, err := net.Listen("unix", at(name))
		check(err)
		t.Cleanup(func() { _ = listener.Close() })
	}
	check(os.Chmod(at("open"), 0o722))
	check(os.Chmod(at("closed"), 0))
	t.Cleanup(func() { _ = os.Chmod(at("closed"), 0o700) })
	for path, want := range map[string]string{
		"relative": domain.SocketInvalid, "/": domain.SocketInvalid, "/a\x00b": domain.SocketInvalid,
		at("nothing"): domain.SocketNotFound, at("closed/s"): domain.SocketAccessDenied, at("file/s"): domain.SocketUnchecked,
		at("alias"): domain.SocketAlias, at("file"): domain.SocketInvalid, at("open"): domain.SocketInvalid, at("through/s"): domain.SocketInvalid,
	} {
		if path == at("closed/s") && os.Getuid() == 0 {
			continue // Root is denied nothing.
		}
		host := r.host
		host.Socket = path
		if _, err := r.connections.Attach(context.Background(), host); refusal(err).Code != want {
			t.Errorf("%q answered %v", path, err)
		}
	}
	r.connections.sockets.owner++
	if _, err := r.connections.Attach(context.Background(), r.host); refusal(err).Code != domain.SocketInvalid {
		t.Error("another owner: ", err)
	}
	if _, err := os.Lstat(r.host.Executable + ".started"); err == nil {
		t.Error("a proxy was started")
	}
}

func TestAttachStartsOnlyTheProvenExecutable(t *testing.T) {
	r := run(t, "")
	link, copied := filepath.Join(r.root, "link"), filepath.Join(r.root, "second")
	if err := os.Symlink(r.host.Executable, link); err != nil {
		t.Fatal(err)
	}
	attempt := func(name string, change func(*client.CodexHost)) {
		t.Helper()
		host := r.host
		change(&host)
		if _, err := r.connections.Attach(context.Background(), host); refusal(err).Code != domain.RouteUnavailable {
			t.Error(name, err)
		}
	}
	attempt("other bytes", func(h *client.CodexHost) { h.SHA256 = strings.Repeat("0", 64) })
	attempt("no digest", func(h *client.CodexHost) { h.SHA256 = "" })
	attempt("a link", func(h *client.CodexHost) { h.Executable = link })
	attempt("no home", func(h *client.CodexHost) { h.Home = "home" })
	if err := os.Link(r.host.Executable, copied); err != nil {
		t.Fatal(err)
	}
	attempt("a second name", func(*client.CodexHost) {})
	if err := errors.Join(os.Remove(copied), os.Chmod(r.host.Executable, 0o770)); err != nil {
		t.Fatal(err)
	}
	attempt("writable by a group", func(*client.CodexHost) {})
	if err := os.Chmod(r.host.Executable, 0o600); err != nil {
		t.Fatal(err)
	}
	attempt("not executable", func(*client.CodexHost) {})
	if _, err := os.Lstat(r.host.Executable + ".started"); err == nil {
		t.Error("it was started")
	}
	r.connections.scratch = "relative"
	if err := os.Chmod(r.host.Executable, 0o700); err != nil {
		t.Fatal(err)
	}
	attempt("no scratch root", func(*client.CodexHost) {})
}

func TestAttachNamesWhyTheProxyFailed(t *testing.T) {
	initialize := func(value any) func(*running) {
		return func(r *running) { r.said["initialize"] = func(map[string]any) any { return value } }
	}
	quick := func(r *running) { r.connections.bounds.call = 300 * time.Millisecond }
	for name, tc := range map[string]struct {
		proxy string
		given func(*running)
		want  string
	}{
		"exits":                  {`exit 3`, nil, domain.ProxyExited},
		"crashes":                {`kill -9 $$`, nil, domain.ProxyExited},
		"no program":             {"", func(r *running) { r.bytes("#!/nothing/there\n") }, domain.ProxyLaunchFailed},
		"slow":                   {`while :; do sleep 0.05; done`, quick, domain.ProxyTimeout},
		"slow and stubborn":      {`trap '' TERM; while :; do sleep 0.05; done`, func(r *running) { quick(r); r.connections.bounds.ended = 100 * time.Millisecond }, domain.ProxyTimeout},
		"never answers":          {"", func(r *running) { quick(r); initialize(nil)(r) }, domain.ProxyTimeout},
		"another protocol":       {`echo hello; while :; do sleep 0.05; done`, nil, domain.ProxyProtocolError},
		"closes its pipes":       {`exec >&- <&-; while :; do sleep 0.05; done`, nil, domain.ProxyProtocolError},
		"goes silent":            {"", func(r *running) { delete(r.said, "initialize") }, domain.ProxyPipeFailed},
		"another home":           {"", initialize(result(identityOf("/other", "unix", "macos", "a"))), domain.ProxyInvalidIdentity},
		"another family":         {"", initialize(result(identityOf("/fixture/home", "windows", "macos", "a"))), domain.ProxyInvalidIdentity},
		"another system":         {"", initialize(result(identityOf("/fixture/home", "unix", "linux", "a"))), domain.ProxyInvalidIdentity},
		"no agent":               {"", initialize(result(identityOf("/fixture/home", "unix", "macos", nil))), domain.ProxyInvalidIdentity},
		"refuses":                {"", initialize([]map[string]any{{"error": map[string]any{"code": -32600, "message": "private"}}}), domain.ProxyRPCError},
		"refuses without code":   {"", initialize([]map[string]any{{"error": map[string]any{"message": "private"}}}), domain.ProxyProtocolError},
		"answers something else": {"", initialize([]map[string]any{{"id": 99, "result": map[string]any{}}}), domain.ProxyProtocolError},
		"answers nothing":        {"", initialize([]map[string]any{{}}), domain.ProxyProtocolError},
		"no text":                {"", initialize([]byte{0x81, 1, 0xff}), domain.ProxyProtocolError},
		"too much":               {"", initialize(append([]byte{0x81, 127, 0, 0, 0, 0, 1, 0, 0, 0}, make([]byte, headBytes)...)), domain.ProxyProtocolError},
	} {
		t.Run(name, func(t *testing.T) {
			r := run(t, tc.proxy)
			if tc.given != nil {
				tc.given(r)
			}
			started := time.Now()
			if _, err := r.connections.Attach(context.Background(), r.host); refusal(err) != (domain.Failure{Code: tc.want}) {
				t.Errorf("answered %v", err)
			}
			if took := time.Since(started); took > 8*time.Second {
				t.Error("took ", took)
			}
			if tc.want != domain.ProxyLaunchFailed {
				r.clean()
			}
		})
	}
}

// bytes makes the executable these bytes and nothing else.
func (r *running) bytes(text string) {
	r.t.Helper()
	if err := os.WriteFile(r.host.Executable, []byte(text), 0o700); err != nil {
		r.t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(text))
	r.host.SHA256 = hex.EncodeToString(sum[:])
}

func TestAttachEndsWithItsCaller(t *testing.T) {
	r := run(t, `while :; do sleep 0.05; done`)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	if _, err := r.connections.Attach(ctx, r.host); refusal(err).Code != domain.RouteUnavailable {
		t.Error(err)
	}
	r.clean()
}

func TestConnectionLeavesTheOwnersQuestionsAlone(t *testing.T) {
	r := run(t, "")
	r.said["thread/read"] = func(map[string]any) any {
		return []map[string]any{{"id": "ask-1", "method": "execCommandApproval", "params": map[string]any{}}, {"id": 7, "method": "account/refresh", "params": map[string]any{}},
			{"method": "turn/started", "params": map[string]any{}}, {"result": map[string]any{"thread": map[string]any{"id": "t", "projectId": "one", "cwd": "/a"}}}}
	}
	if _, err := r.attach().Thread(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); !strings.Contains(r.seen(), "-32601") && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	if got := r.seen(); strings.Count(got, "-32601") != 1 {
		t.Error("answered ", got)
	}
}

func TestProjectsRefuseAListThatIsNone(t *testing.T) {
	row := map[string]any{"id": "one", "roots": []any{}}
	pages := func(next any, rows ...any) func(map[string]any) any {
		return func(map[string]any) any { return result(map[string]any{"data": rows, "nextCursor": next}) }
	}
	for name, page := range map[string]func(map[string]any) any{
		"no rows":        func(map[string]any) any { return result(map[string]any{}) },
		"no object":      func(map[string]any) any { return result("projects") },
		"an odd project": pages(nil, map[string]any{"id": "a b", "roots": []any{}}),
		"no roots":       pages(nil, map[string]any{"id": "one"}),
		"no project":     pages(nil, "one"),
		"the same page":  pages("again", row),
		"an empty page":  pages("", row),
		"a number":       pages(2, row),
		"without an end": func(params map[string]any) any {
			from, _ := params["cursor"].(string)
			return result(map[string]any{"data": []any{map[string]any{"id": "p" + from, "roots": []any{}}}, "nextCursor": from + "x"})
		},
	} {
		r := run(t, "")
		r.said["project/list"] = page
		if got, err := r.attach().Projects(context.Background()); refusal(err) != *domain.RefuseRoute(domain.ProjectCatalogue) || got != nil {
			t.Error(name, got, err)
		}
	}
	r := run(t, "")
	r.said["project/list"] = func(map[string]any) any { return []map[string]any{{"error": map[string]any{"code": 1}}} }
	if _, err := r.attach().Projects(context.Background()); refusal(err).Code != domain.ProxyRPCError {
		t.Error("refused: ", err)
	}
}

func modelRow(id string, more map[string]any) map[string]any {
	row := map[string]any{"id": id, "model": "model-" + id, "displayName": id, "hidden": false, "supportedReasoningEfforts": []any{}}
	for key, value := range more {
		row[key] = value
	}
	return row
}

func TestConnectionListsEveryModel(t *testing.T) {
	r := run(t, "")
	r.said["model/list"] = func(params map[string]any) any {
		if params["limit"] != float64(pageSize) || params["includeHidden"] != true {
			t.Error("asked for ", params)
		}
		if params["cursor"] == nil {
			return result(map[string]any{"data": []any{modelRow("a", map[string]any{"hidden": true, "isDefault": false})}, "nextCursor": "2"})
		}
		return result(map[string]any{"data": []any{modelRow("b", map[string]any{"isDefault": true, "defaultReasoningEffort": "medium",
			"supportedReasoningEfforts": []any{map[string]any{"reasoningEffort": "medium"}}})}, "nextCursor": nil})
	}
	models, err := r.attach().Models(context.Background())
	medium := "medium"
	if err != nil || !reflect.DeepEqual(models, []domain.RuntimeModel{
		{ID: "a", Model: "model-a", DisplayName: "a", Hidden: true},
		{ID: "b", Model: "model-b", DisplayName: "b", Default: true, SupportedEfforts: []string{"medium"}, DefaultEffort: &medium},
	}) {
		t.Error(models, err)
	}
}

func TestConnectionRefusesAModelListThatIsNone(t *testing.T) {
	page := func(next any, rows ...any) func(map[string]any) any {
		return func(map[string]any) any {
			return result(map[string]any{"data": append([]any{}, rows...), "nextCursor": next})
		}
	}
	effort := []any{map[string]any{"reasoningEffort": "low"}}
	for name, said := range map[string]func(map[string]any) any{
		"a repeated cursor":       page("again"),
		"a duplicate model":       page(nil, modelRow("a", nil), modelRow("b", map[string]any{"model": "model-a"})),
		"a duplicate ID":          page(nil, modelRow("a", nil), modelRow("a", map[string]any{"model": "other"})),
		"an effort not listed":    page(nil, modelRow("a", map[string]any{"supportedReasoningEfforts": effort, "defaultReasoningEffort": "high"})),
		"no default effort":       page(nil, modelRow("a", map[string]any{"supportedReasoningEfforts": effort})),
		"a mark that is no truth": page(nil, modelRow("a", map[string]any{"isDefault": "true"})),
		"no end said":             func(map[string]any) any { return result(map[string]any{"data": []any{}}) },
	} {
		r := run(t, "")
		r.said["model/list"] = said
		if got, err := r.attach().Models(context.Background()); refusal(err).Code != domain.ProxyProtocolError || got != nil {
			t.Error(name, got, err)
		}
	}
}

func TestThreadRefusesAnother(t *testing.T) {
	for name, thread := range map[string]any{"another": map[string]any{"id": "x", "projectId": "one", "cwd": "/a"}, "no project": map[string]any{"id": "t", "projectId": nil, "cwd": "/a"},
		"no folder": map[string]any{"id": "t", "projectId": "one"}, "nothing": nil} {
		r := run(t, "")
		r.said["thread/read"] = func(map[string]any) any { return result(map[string]any{"thread": thread}) }
		if _, err := r.attach().Thread(context.Background(), "t"); refusal(err).Code != domain.ObservationRefused {
			t.Error(name, err)
		}
	}
}

func TestSameSeesWhatWasReplaced(t *testing.T) {
	r := run(t, "")
	attached := r.attach()
	_ = r.listener.Close()
	if err := attached.Same(context.Background()); refusal(err).Code != domain.SocketNotFound {
		t.Error("no socket: ", err)
	}
	// Another file is there first, so that the inode is not given out again.
	if err := os.WriteFile(filepath.Join(r.root, "filler"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.listen()
	if err := attached.Same(context.Background()); refusal(err).Code != domain.SocketInvalid {
		t.Error("another socket: ", err)
	}

	r = run(t, "")
	attached = r.attach()
	raw, err := os.ReadFile(r.host.Executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.host.Executable, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := attached.Same(context.Background()); refusal(err).Code != domain.RouteUnavailable {
		t.Error("another executable: ", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if attached.Same(ctx) == nil {
		t.Error("cancelled")
	}
}

// The server that was proven is the only one attached to: another one at the path
// is refused before a proxy starts.
func TestAttachRefusesAnotherServerThanTheProvenOne(t *testing.T) {
	r := run(t, "")
	proven := ServerOf(r.host.Socket)
	if proven == (domain.ServerIdentity{}) {
		t.Fatal("no identity")
	}
	other := proven
	other.Made++
	r.host.Server = other
	if connection, err := r.connections.Attach(context.Background(), r.host); err == nil || refusal(err).Code != domain.DaemonIdentityMismatch {
		if connection != nil {
			_ = connection.Close()
		}
		t.Fatal(err)
	}
	if _, err := os.Lstat(r.host.Executable + ".started"); !os.IsNotExist(err) {
		t.Fatal("a proxy was started", err)
	}
	r.host.Server = proven
	if err := r.attach().Close(); err != nil {
		t.Fatal(err)
	}
}
