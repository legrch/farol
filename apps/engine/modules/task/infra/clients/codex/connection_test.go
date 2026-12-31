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
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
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

func refusal(err error) domain.CodexFailure {
	var failed *domain.CodexFailure
	if !errors.As(err, &failed) {
		return domain.CodexFailure{Code: fmt.Sprint("another error: ", err)}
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
	if err != nil || !reflect.DeepEqual(projects, []codex.Project{{ID: "one", Roots: []string{"/a"}}, {ID: "two"}}) {
		t.Error(projects, err)
	}
	thread, err := attached.Thread(context.Background(), "t")
	if err != nil || thread != (codex.Thread{ID: "t", ProjectID: "one", Directory: "/a"}) {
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

// bytes makes the executable these bytes and nothing else.
func (r *running) bytes(text string) {
	r.t.Helper()
	if err := os.WriteFile(r.host.Executable, []byte(text), 0o700); err != nil {
		r.t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(text))
	r.host.SHA256 = hex.EncodeToString(sum[:])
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

func TestTheRouteConnectionsWorkBelowTheStateDirectory(t *testing.T) {
	if got := NewRouteConnections("/state").scratch; got != "/state/codex-route" {
		t.Fatal(got)
	}
}
