//go:build darwin || linux

package socket

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

func TestNativeConnectorSocketLaunchPublicationRefusesAppendedByte(t *testing.T) {
	f := newNativeConnector(t, nil)
	name := filepath.Join(f.listener.root, "computer-go-launch.json")
	f.listener.beforeLaunchReadback = func() {
		file, err := os.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := file.Write([]byte(" "))
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			t.Fatal("append fixture failed", writeErr, closeErr)
		}
	}
	data := []byte("synthetic-complete-launch\n")
	published, digest, err := f.listener.PublishLaunch(context.Background(), data)
	f.remember(t, name)
	if err == nil || published != "" || digest != "" {
		t.Fatal("appended byte accepted as an exact publication")
	}
	if _, _, err := f.listener.PublishLaunch(context.Background(), data); err == nil {
		t.Fatal("refused publication retried")
	}
	actual, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(actual, append(data, ' ')) {
		t.Fatal("refused publication evidence changed", err)
	}
	nativeConnectorClose(t, f)
}

func TestNativeConnectorSocketLaunchPublicationAnchorsSecretWrite(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(map[bool]string{false: "original", true: "parent-substitution"}[replace], func(t *testing.T) {
			f := newNativeConnector(t, nil)
			root := f.listener.root
			original := root
			var destination string
			if replace {
				holder, err := os.MkdirTemp(socketParent, "farol-native-launch-")
				if err != nil {
					t.Fatal(err)
				}
				f.remember(t, holder)
				destination = filepath.Join(holder, "destination")
				if err := os.Mkdir(destination, 0700); err != nil {
					t.Fatal(err)
				}
				f.remember(t, destination)
				original = filepath.Join(holder, "original")
				f.listener.beforeLaunchOpen = func() {
					if err := os.Rename(root, original); err != nil {
						t.Fatal(err)
					}
					f.owned[original], f.owned[filepath.Join(original, "computer.sock")] = f.owned[root], f.owned[addressOf(f.listener).SocketPath]
					delete(f.owned, root)
					delete(f.owned, addressOf(f.listener).SocketPath)
					if err := os.Symlink(destination, root); err != nil {
						t.Fatal(err)
					}
					f.remember(t, root)
				}
			}
			data := []byte("synthetic-token-must-stay-in-qualified-root\n")
			published, digest, err := f.listener.PublishLaunch(context.Background(), data)
			name := filepath.Join(original, "computer-go-launch.json")
			f.remember(t, name)
			actual, readErr := os.ReadFile(name)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if replace {
				if err == nil || len(actual) != 0 {
					t.Fatal("substitution published secret bytes")
				}
				if entries, err := os.ReadDir(destination); err != nil || len(entries) != 0 {
					t.Fatal("substituted destination received a file")
				}
			} else {
				hash := sha256.Sum256(data)
				if err != nil || published != name || digest != hex.EncodeToString(hash[:]) || !bytes.Equal(actual, data) {
					t.Fatal("publication did not retain exact bytes", err)
				}
				info, err := os.Lstat(name)
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatal("launch file mode")
				}
			}
			if _, _, err := f.listener.PublishLaunch(context.Background(), data); err == nil {
				t.Fatal("publication attempt retried")
			}
			nativeConnectorClose(t, f)
		})
	}
}

// These tests require the sole disposable native lane. They qualify native UDS
// transport only: no Electron, provider, module policy, child or package evidence.
// Do not run in parallel. Every wait is bounded; a timeout is never a rejection.
const nativeConnectorWait = 3 * time.Second

type nativeConnectorFixture struct {
	listener *Listener
	cancel   context.CancelFunc
	calls    atomic.Int32
	owned    map[string]os.FileInfo
	preserve bool
}

// addressOf is where a listener of these tests serves.
func addressOf(listener *Listener) testEndpoint {
	path, token := listener.Address()
	return testEndpoint{Binding: nativeBinding(), SocketPath: path, Token: token}
}

func newNativeConnector(t *testing.T, handle func(context.Context, envelope.Request) (*envelope.Outcome, error)) *nativeConnectorFixture {
	t.Helper()
	f := &nativeConnectorFixture{owned: make(map[string]os.FileInfo)}
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	listener, stage, err := listen(ctx, ownedBy(nativeBinding()), testPublished(), map[string]envelope.Method{"computer.workspace.list": {Handle: func(ctx context.Context, req envelope.Request) (*envelope.Outcome, error) {
		f.calls.Add(1)
		if handle != nil {
			return handle(ctx, req)
		}
		return &envelope.Outcome{Status: "ok", Data: json.RawMessage(`{"native":true}`)}, nil
	}}}, nil)
	if err != nil {
		cancel()
		// Listen does not report a partially created root. Do not search
		// for or reclaim paths whose ownership cannot be established.
		t.Fatalf("Listen failed at %s", stage)
	}
	f.listener = listener
	f.owned[listener.root] = listener.rootInfo
	f.owned[addressOf(listener).SocketPath] = listener.socketInfo
	t.Cleanup(func() {
		cancel()
		ctx, stop := context.WithTimeout(context.Background(), nativeConnectorWait)
		defer stop()
		if err := listener.Close(ctx); err != nil {
			t.Errorf("listener settlement unknown; preserve %s: %v", listener.root, err)
			return
		}
		if f.preserve {
			t.Errorf("path ownership unknown; preserve %s", listener.root)
			return
		}
		// Inspect the complete exact manifest before removing anything. Avoid
		// TempDir/RemoveAll: neither may erase evidence after an uncertain Close.
		paths := make([]string, 0, len(f.owned))
		for path, expected := range f.owned {
			current, err := os.Lstat(path)
			if err != nil || !os.SameFile(expected, current) || expected.Mode().Type() != current.Mode().Type() {
				t.Errorf("owned path changed; preserve %s", path)
				return
			}
			if current.IsDir() {
				entries, err := os.ReadDir(path)
				if err != nil {
					t.Errorf("cannot inspect owned root; preserve %s: %v", path, err)
					return
				}
				for _, entry := range entries {
					if _, ok := f.owned[filepath.Join(path, entry.Name())]; !ok {
						t.Errorf("unexpected entry; preserve %s", path)
						return
					}
				}
			}
			paths = append(paths, path)
		}
		sort.Slice(paths, func(i, j int) bool { return len(paths[i]) > len(paths[j]) })
		for _, path := range paths {
			if err := os.Remove(path); err != nil {
				t.Errorf("exact owned cleanup stopped at %s: %v", path, err)
				return
			}
		}
	})
	return f
}

func (f *nativeConnectorFixture) remember(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		f.preserve = true
		t.Fatal("cannot record exact owned path:", err)
	}
	f.owned[path] = info
}

func nativeConnectorDial(t *testing.T, path string) *net.UnixConn {
	t.Helper()
	connection, err := net.DialTimeout("unix", path, nativeConnectorWait)
	if err != nil {
		t.Fatal("native dial:", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	client, ok := connection.(*net.UnixConn)
	if !ok {
		t.Fatal("dial did not return a native Unix connection")
	}
	nativeConnectorDeadline(t, client)
	return client
}

func nativeConnectorDeadline(t *testing.T, client net.Conn) {
	t.Helper()
	if err := client.SetDeadline(time.Now().Add(nativeConnectorWait)); err != nil {
		t.Fatal(err)
	}
}

func nativeConnectorConnections(t *testing.T, listener *Listener, want int) {
	t.Helper()
	deadline := time.NewTimer(nativeConnectorWait)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		listener.mu.Lock()
		count := len(listener.connections)
		listener.mu.Unlock()
		if count == want {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("native connection settlement timed out: got %d, want %d", count, want)
		case <-tick.C:
		}
	}
}

func nativeConnectorClosed(t *testing.T, client net.Conn) {
	t.Helper()
	nativeConnectorDeadline(t, client)
	if err := connectorCloseProof(client, nil); err != nil {
		t.Fatal(err)
	}
}

func nativeConnectorClosedForOwner(t *testing.T, client net.Conn, request wire.Request) {
	t.Helper()
	nativeConnectorDeadline(t, client)
	if err := connectorCloseProof(client, &request); err != nil {
		t.Fatal(err)
	}
}

func nativeConnectorClose(t *testing.T, f *nativeConnectorFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), nativeConnectorWait)
	defer cancel()
	if err := f.listener.Close(ctx); err != nil {
		t.Fatal("native Close did not settle:", err)
	}
	nativeConnectorConnections(t, f.listener, 0)
}

func nativeConnectorAuth(t *testing.T, client net.Conn, endpoint testEndpoint) {
	t.Helper()
	nativeConnectorDeadline(t, client)
	writeConnectorJSON(t, client, testHello{Binding: endpoint.Binding, Token: endpoint.Token})
	var ack testBinding
	readConnectorJSON(t, client, &ack)
	if ack != endpoint.Binding {
		t.Fatal("native authentication acknowledgement crossed binding")
	}
}

// The handshake is the first ordinary request unless id names a later one.
func nativeConnectorHandshake(t *testing.T, client net.Conn, endpoint testEndpoint, id ...string) wire.Context {
	t.Helper()
	b := endpoint.Binding
	hello := testCallID(1)
	if len(id) == 1 {
		hello = id[0]
	}
	nativeConnectorDeadline(t, client)
	writeConnectorJSON(t, client, wire.Request{Jsonrpc: "2.0", Id: hello, Method: "core.handshake", Params: wire.Call{Body: nativeConnectorHandshakeBody(t, b)}})
	var reply wire.Response
	readConnectorJSON(t, client, &reply)
	bound := wire.Context{ProfileId: b.ProfileId, BackendGeneration: b.BackendGeneration}
	if reply.Jsonrpc != "2.0" || reply.Id == nil || *reply.Id != hello || reply.Error != nil || reply.Result == nil || reply.Result.Status != "ok" || reply.Result.RequestId != hello || reply.Result.Context != bound || reply.Result.OperationId != nil {
		t.Fatal("native canonical handshake response mismatch")
	}
	var identity wire.Identity
	if err := json.Unmarshal(reply.Result.Data, &identity); err != nil {
		t.Fatal(err)
	}
	expected := wire.Identity{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: b.BuildId, ProfileId: b.ProfileId, BackendGeneration: b.BackendGeneration, Capabilities: []string{"core.status", "computer.workspace.list"}, MaxFrameBytes: ipc.MaxFrameBytes}
	if !reflect.DeepEqual(identity, expected) {
		t.Fatal("native canonical identity/capabilities mismatch")
	}
	return bound
}

func nativeConnectorHandshakeBody(t *testing.T, b testBinding) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: b.BuildId, ProfileId: b.ProfileId})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func nativeConnectorRequest(t *testing.T, client net.Conn, id, method string, bound wire.Context, operation *string) wire.Response {
	t.Helper()
	nativeConnectorDeadline(t, client)
	writeConnectorJSON(t, client, wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: wire.Call{Context: &bound, OperationId: operation, Body: json.RawMessage(`{}`)}})
	var reply wire.Response
	readConnectorJSON(t, client, &reply)
	if reply.Jsonrpc != "2.0" || reply.Id == nil || *reply.Id != id {
		t.Fatal("uncorrelated native response")
	}
	return reply
}

func nativeConnectorRetainedInert(t *testing.T, f *nativeConnectorFixture, path string, root string) {
	t.Helper()
	for _, exact := range []string{root, path} {
		info, err := os.Lstat(exact)
		if err != nil || !os.SameFile(f.owned[exact], info) {
			t.Fatalf("Close removed/replaced retained endpoint evidence: %s", exact)
		}
	}
	connection, err := net.DialTimeout("unix", path, nativeConnectorWait)
	if connection != nil {
		_ = connection.Close()
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("retained endpoint did not refuse a new connection: %v", err)
	}
}

// Retire is the step after Close for when no reader of the endpoint is left: it
// takes what this listener made and nothing else.
func TestNativeConnectorRetire(t *testing.T) {
	ctx := context.Background()
	open := newNativeConnector(t, nil)
	path, digest, err := open.listener.PublishLaunch(ctx, []byte(`{}`))
	if err != nil || digest == "" {
		t.Fatal(err)
	}
	root := filepath.Dir(path)
	open.listener.Retire()
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("a listener which has not closed lost its files", err)
	}
	if err := open.listener.Close(ctx); err != nil {
		t.Fatal(err)
	}
	open.listener.Retire()
	open.listener.Retire()
	clear(open.owned) // Nothing is left for the fixture to remove.
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the private directory stayed", err)
	}

	// Another's file keeps the directory, and only that file.
	shared := newNativeConnector(t, nil)
	root = filepath.Dir(addressOf(shared.listener).SocketPath)
	other := filepath.Join(root, "other")
	if err := os.WriteFile(other, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	clear(shared.owned)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if err := shared.listener.Close(ctx); err != nil {
		t.Fatal(err)
	}
	shared.listener.Retire()
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 || entries[0].Name() != "other" {
		t.Fatal("not only the other file is left", entries, err)
	}

	// A directory put in the listener's place is not its own.
	replaced := newNativeConnector(t, nil)
	root = filepath.Dir(addressOf(replaced.listener).SocketPath)
	if err := replaced.listener.Close(ctx); err != nil {
		t.Fatal(err)
	}
	moved := root + "-moved"
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root); _ = os.RemoveAll(moved) })
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	clear(replaced.owned)
	replaced.listener.Retire()
	for _, kept := range []string{root, filepath.Join(moved, "computer.sock")} {
		if _, err := os.Lstat(kept); err != nil {
			t.Fatal("removed what was not its own", err)
		}
	}
	// A file of the same kind put where the listener's own was is not its own.
	for _, name := range []string{"computer.sock", "computer-go-launch.json"} {
		swapped := newNativeConnector(t, nil)
		path, _, err := swapped.listener.PublishLaunch(ctx, []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Dir(path)
		clear(swapped.owned)
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		if err := swapped.listener.Close(ctx); err != nil {
			t.Fatal(err)
		}
		// Made while the original still stands, so that it has an inode of its own.
		other := filepath.Join(root, "replacement")
		if name == "computer-go-launch.json" {
			if err := os.WriteFile(other, []byte(`{}`), 0600); err != nil {
				t.Fatal(err)
			}
		} else {
			replacement, err := net.ListenUnix("unix", &net.UnixAddr{Name: other, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			replacement.SetUnlinkOnClose(false)
			t.Cleanup(func() { _ = replacement.Close() })
		}
		if err := os.Rename(other, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
		swapped.listener.Retire()
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 || entries[0].Name() != name {
			t.Fatal("not only the replacement is left", name, entries, err)
		}
	}

	var none *Listener
	none.Retire()
}

func TestNativeConnectorSocketPrivateRootAndIdentity(t *testing.T) {
	f := newNativeConnector(t, nil)
	other := newNativeConnector(t, nil)
	endpoint := addressOf(f.listener)
	root := filepath.Dir(endpoint.SocketPath)
	if root != f.listener.root || filepath.Dir(root) != socketParent || filepath.Base(endpoint.SocketPath) != "computer.sock" {
		t.Fatal("connector did not select its own private native path")
	}
	// Darwin's sun_path holds 104 bytes and Linux's 108; the smaller limit holds.
	if len(endpoint.SocketPath) >= 104 {
		t.Fatalf("socket path is too long: %d", len(endpoint.SocketPath))
	}
	if root == other.listener.root || endpoint.Token == addressOf(other.listener).Token {
		t.Fatal("independent connector lifetimes reused a path or secret")
	}
	for _, path := range []string{root, endpoint.SocketPath} {
		canonical, err := filepath.EvalSymlinks(path)
		if err != nil || canonical != path {
			t.Fatalf("noncanonical native path: %s", path)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Getuid()) {
			t.Fatal("native path is not owned by the current user")
		}
		if path == root {
			if !info.IsDir() || info.Mode().Perm() != 0700 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
				t.Fatal("native root is not a private ordinary 0700 directory")
			}
		} else if info.Mode()&os.ModeSocket == 0 || stat.Nlink != 1 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			t.Fatal("native endpoint is not a singly linked ordinary socket")
		}
	}
	if !safeRoot(root, f.owned[root]) || !safeSocket(f.owned[endpoint.SocketPath]) || !f.listener.pathsCurrent() {
		t.Fatal("fresh native paths failed qualification")
	}
	if !ownedBy(endpoint.Binding).Valid(endpoint.SocketPath, endpoint.Token) {
		t.Fatal("native endpoint violates its owner's contract")
	}
	nativeConnectorClose(t, f)
	nativeConnectorRetainedInert(t, f, endpoint.SocketPath, root)
}

func TestNativeConnectorSocketSameUserAuthCanonicalHandshakeAndRoutes(t *testing.T) {
	requests := make(chan envelope.Request, 1)
	f := newNativeConnector(t, func(_ context.Context, req envelope.Request) (*envelope.Outcome, error) {
		select {
		case requests <- req:
		default:
			return nil, errors.New("unexpected additional native dispatch")
		}
		return &envelope.Outcome{Status: "ok", Data: json.RawMessage(`{"native":true}`)}, nil
	})
	endpoint := addressOf(f.listener)
	client := nativeConnectorDial(t, endpoint.SocketPath)
	// Actual kernel peer credentials on a real same-user socket. No alternate
	// uid/account is created; a different user is substituted at the system call
	// in the per-system tests.
	if !sameUser(client) {
		t.Fatal("actual same-user native peer credentials failed")
	}
	nativeConnectorAuth(t, client, endpoint)
	bound := wire.Context{ProfileId: endpoint.Binding.ProfileId, BackendGeneration: endpoint.Binding.BackendGeneration}
	before := nativeConnectorRequest(t, client, testCallID(1), "computer.workspace.list", bound, nil)
	if before.Error == nil || before.Error.Code != -32001 || f.calls.Load() != 0 {
		t.Fatal("native auth bypassed canonical handshake")
	}
	bound = nativeConnectorHandshake(t, client, endpoint, testCallID(2))
	reply := nativeConnectorRequest(t, client, testCallID(3), "computer.workspace.list", bound, nil)
	if reply.Error != nil || reply.Result == nil || reply.Result.Status != "ok" || reply.Result.RequestId != testCallID(3) || reply.Result.Context != bound || reply.Result.OperationId != nil || string(reply.Result.Data) != `{"native":true}` {
		t.Fatal("allowed native route did not return the owner response")
	}
	select {
	case req := <-requests:
		if req.RequestID != testCallID(3) || req.OperationID != "" || string(req.Body) != `{}` {
			t.Fatal("native route changed owner request identity")
		}
	case <-time.After(nativeConnectorWait):
		t.Fatal("native owner request was not observed")
	}
	reply = nativeConnectorRequest(t, client, testCallID(4), "computer.settings.document.publish", bound, testText("not-owned"))
	if reply.Error != nil || reply.Result == nil || reply.Result.Status != "unavailable" || reply.Result.Code == nil || *reply.Result.Code != "capability_unavailable" {
		t.Fatal("connector exposed an authority issuer")
	}
	stale := bound
	stale.BackendGeneration = "old-backend"
	reply = nativeConnectorRequest(t, client, testCallID(5), "computer.workspace.list", stale, nil)
	if reply.Error == nil || reply.Error.Code != -32002 {
		t.Fatal("stale native context was accepted")
	}
	reply = nativeConnectorRequest(t, client, testCallID(3), "computer.workspace.list", bound, nil)
	if reply.Error == nil || reply.Error.Code != -32600 || f.calls.Load() != 1 {
		t.Fatal("duplicate/stale/forbidden request dispatched")
	}
	nativeConnectorClose(t, f)
	nativeConnectorClosed(t, client)
}

// Pipeline a valid canonical handshake and allowed route behind an invalid hello.
// A refusal must close the real stream before any queued owner work can run.
func nativeConnectorRejectedPipeline(t *testing.T, client net.Conn, hello testHello, binding testBinding) {
	t.Helper()
	var packet bytes.Buffer
	writeConnectorJSON(t, &packet, hello)
	writeConnectorJSON(t, &packet, wire.Request{Jsonrpc: "2.0", Id: testCallID(1), Method: "core.handshake", Params: wire.Call{Body: nativeConnectorHandshakeBody(t, binding)}})
	bound := wire.Context{ProfileId: binding.ProfileId, BackendGeneration: binding.BackendGeneration}
	writeConnectorJSON(t, &packet, wire.Request{Jsonrpc: "2.0", Id: testCallID(2), Method: "computer.workspace.list", Params: wire.Call{Context: &bound, Body: json.RawMessage(`{}`)}})
	nativeConnectorDeadline(t, client)
	// A refused peer may disconnect before this write (ENOTCONN).
	// Readback must prove closure; callers independently assert zero dispatch.
	if _, err := io.Copy(client, &packet); err != nil && !errors.Is(err, syscall.EPIPE) && !errors.Is(err, syscall.ECONNRESET) && !errors.Is(err, syscall.ENOTCONN) {
		t.Fatal("unexpected pipeline write failure:", err)
	}
	nativeConnectorClosed(t, client)
}

func TestNativeConnectorSocketWrongAuthOrBindingNeverDispatches(t *testing.T) {
	f := newNativeConnector(t, nil)
	endpoint := addressOf(f.listener)
	for _, field := range []string{"token", "build", "profile", "backend", "runtime", "generation"} {
		t.Run(field, func(t *testing.T) {
			hello := testHello{Binding: endpoint.Binding, Token: endpoint.Token}
			switch field {
			case "token":
				if hello.Token[0] == 'a' {
					hello.Token = "b" + hello.Token[1:]
				} else {
					hello.Token = "a" + hello.Token[1:]
				}
			case "build":
				hello.Binding.BuildId = "other-build"
			case "profile":
				hello.Binding.ProfileId = "other-profile"
			case "backend":
				hello.Binding.BackendGeneration = "other-backend"
			case "runtime":
				hello.Binding.RuntimeId = "other-runtime"
			case "generation":
				hello.Binding.ConnectorGeneration = "9007199254740994"
			}
			raw, err := json.Marshal(hello)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, read := ownedBy(hello.Binding).Greet(raw); !read {
				t.Fatal("negative fixture is malformed rather than mismatched")
			}
			client := nativeConnectorDial(t, endpoint.SocketPath)
			nativeConnectorRejectedPipeline(t, client, hello, endpoint.Binding)
			nativeConnectorConnections(t, f.listener, 0)
			if f.calls.Load() != 0 {
				t.Fatal("invalid native identity reached the owner")
			}
		})
	}
	nativeConnectorClose(t, f)
	if f.calls.Load() != 0 {
		t.Fatal("queued owner dispatch appeared after refusal")
	}
}

func TestNativeConnectorSocketCloseOrCancelTerminatesExactStreams(t *testing.T) {
	for _, trigger := range []string{"close", "cancel"} {
		t.Run(trigger, func(t *testing.T) {
			entered, canceled := make(chan struct{}), make(chan struct{})
			f := newNativeConnector(t, func(ctx context.Context, _ envelope.Request) (*envelope.Outcome, error) {
				close(entered)
				select {
				case <-ctx.Done():
					close(canceled)
					return nil, ctx.Err()
				case <-time.After(2 * nativeConnectorWait):
					return nil, errors.New("native fixture owner cancellation timed out")
				}
			})
			other := newNativeConnector(t, nil)
			endpoint := addressOf(f.listener)
			var clients []*net.UnixConn
			var ownerActive *net.UnixConn
			var originalRequest wire.Request
			for _, phase := range []string{"idle-auth", "partial-header", "partial-body", "authenticated", "handshaken", "owner-active"} {
				client := nativeConnectorDial(t, endpoint.SocketPath)
				clients = append(clients, client)
				switch phase {
				case "partial-header":
					if _, err := client.Write([]byte{0, 0}); err != nil {
						t.Fatal(err)
					}
				case "partial-body":
					if _, err := client.Write([]byte{0, 0, 0, 10, '{'}); err != nil {
						t.Fatal(err)
					}
				case "authenticated", "handshaken", "owner-active":
					nativeConnectorAuth(t, client, endpoint)
					if phase != "authenticated" {
						bound := nativeConnectorHandshake(t, client, endpoint)
						if phase == "owner-active" {
							ownerActive = client
							originalRequest = wire.Request{Jsonrpc: "2.0", Id: testCallID(2), Method: "computer.workspace.list", Params: wire.Call{Context: &bound, Body: json.RawMessage(`{}`)}}
							writeConnectorJSON(t, client, originalRequest)
						}
					}
				}
				// Do not depend on sleeps or assume dial means accept completed.
				nativeConnectorConnections(t, f.listener, len(clients))
			}
			select {
			case <-entered:
			case <-time.After(nativeConnectorWait):
				t.Fatal("native owner did not enter")
			}
			if trigger == "cancel" {
				f.cancel()
				select {
				case <-f.listener.closeDone:
				case <-time.After(nativeConnectorWait):
					t.Fatal("parent cancellation did not settle the native listener")
				}
			}
			nativeConnectorClose(t, f)
			select {
			case <-canceled:
			default:
				t.Fatal("successful Close preceded owner cancellation settlement")
			}
			for _, client := range clients {
				if client == ownerActive {
					// Cancellation may race one fully buffered original terminal
					// response; every other stream retains strict no-frame closure.
					nativeConnectorClosedForOwner(t, client, originalRequest)
				} else {
					nativeConnectorClosed(t, client)
				}
			}
			if f.calls.Load() != 1 {
				t.Fatal("shutdown dispatched unexpected owner work")
			}
			nativeConnectorRetainedInert(t, f, endpoint.SocketPath, f.listener.root)
			// Repeated Close observes the same settled handles and retains the paths.
			nativeConnectorClose(t, f)
			nativeConnectorRetainedInert(t, f, endpoint.SocketPath, f.listener.root)
			otherEndpoint := addressOf(other.listener)
			otherClient := nativeConnectorDial(t, otherEndpoint.SocketPath)
			nativeConnectorAuth(t, otherClient, otherEndpoint)
			bound := nativeConnectorHandshake(t, otherClient, otherEndpoint)
			reply := nativeConnectorRequest(t, otherClient, testCallID(2), "computer.workspace.list", bound, nil)
			if reply.Result == nil || reply.Result.Status != "ok" || other.calls.Load() != 1 {
				t.Fatal("shutdown affected an independent native connector")
			}
		})
	}
}

func TestNativeConnectorSocketCloseDeadlineRetainsUnsettledOwner(t *testing.T) {
	entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	f := newNativeConnector(t, func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		close(entered)
		// Model an owner whose work does not settle on stream cancellation,
		// with a fixture-only final bound if assertions/cleanup cannot release it.
		select {
		case <-release:
		case <-time.After(2 * nativeConnectorWait):
		}
		close(returned)
		return &envelope.Outcome{Status: "ok"}, nil
	})
	// Release precedes fixture cleanup even after a failed assertion. No orphan
	// handler may force a cleanup that pretends Close succeeded.
	var releaseOnce sync.Once
	releaseOwner := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseOwner)
	endpoint := addressOf(f.listener)
	client := nativeConnectorDial(t, endpoint.SocketPath)
	nativeConnectorAuth(t, client, endpoint)
	bound := nativeConnectorHandshake(t, client, endpoint)
	writeConnectorJSON(t, client, wire.Request{Jsonrpc: "2.0", Id: testCallID(2), Method: "computer.workspace.list", Params: wire.Call{Context: &bound, Body: json.RawMessage(`{}`)}})
	select {
	case <-entered:
	case <-time.After(nativeConnectorWait):
		t.Fatal("native unsettled owner did not enter")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := f.listener.Close(ctx)
	if !errors.Is(err, errTestOwner) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close misclassified unsettled owner: %v", err)
	}
	nativeConnectorClosed(t, client)
	select {
	case <-returned:
		t.Fatal("Close claimed cancellation of owner work")
	case <-f.listener.closeDone:
		t.Fatal("Close marked an unsettled owner complete")
	default:
	}
	nativeConnectorRetainedInert(t, f, endpoint.SocketPath, f.listener.root)
	if f.calls.Load() != 1 {
		t.Fatal("Close replayed owner work")
	}
	releaseOwner()
	nativeConnectorClose(t, f)
	select {
	case <-returned:
	default:
		t.Fatal("settled Close preceded explicit owner release")
	}
	nativeConnectorRetainedInert(t, f, endpoint.SocketPath, f.listener.root)
	// A second Close observes the original shutdown after explicit owner release;
	// it proves neither cancellation of owner work nor acceptance of its result.
}

func TestNativeConnectorSocketChangedPathsNeverDispatch(t *testing.T) {
	for _, change := range []string{"root-mode", "root-identity", "root-symlink", "socket-file", "socket-identity", "socket-symlink"} {
		t.Run(change, func(t *testing.T) {
			f := newNativeConnector(t, nil)
			endpoint := addressOf(f.listener)
			root, dialPath := f.listener.root, endpoint.SocketPath
			switch change {
			case "root-mode":
				if err := os.Chmod(root, 0755); err != nil {
					t.Fatal(err)
				}
			case "root-identity", "root-symlink":
				holder, err := os.MkdirTemp(socketParent, "farol-native-")
				if err != nil {
					t.Fatal(err)
				}
				f.remember(t, holder)
				moved := filepath.Join(holder, "moved")
				if err := os.Rename(root, moved); err != nil {
					t.Fatal(err)
				}
				dialPath = filepath.Join(moved, "computer.sock")
				f.owned[moved], f.owned[dialPath] = f.owned[root], f.owned[endpoint.SocketPath]
				delete(f.owned, root)
				delete(f.owned, endpoint.SocketPath)
				if change == "root-identity" {
					err = os.Mkdir(root, 0700)
				} else {
					err = os.Symlink(moved, root)
				}
				if err != nil {
					f.preserve = true
					t.Fatal(err)
				}
				f.remember(t, root)
			default:
				dialPath = filepath.Join(root, "original.sock")
				if err := os.Rename(endpoint.SocketPath, dialPath); err != nil {
					t.Fatal(err)
				}
				f.owned[dialPath] = f.owned[endpoint.SocketPath]
				delete(f.owned, endpoint.SocketPath)
				var err error
				switch change {
				case "socket-file":
					file, createErr := os.OpenFile(endpoint.SocketPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
					err = createErr
					if err == nil {
						err = file.Close()
					}
				case "socket-identity":
					var replacement *net.UnixListener
					replacement, err = net.ListenUnix("unix", &net.UnixAddr{Name: endpoint.SocketPath, Net: "unix"})
					if err == nil {
						replacement.SetUnlinkOnClose(false)
						err = replacement.Close()
					}
				case "socket-symlink":
					err = os.Symlink(dialPath, endpoint.SocketPath)
				}
				if err != nil {
					f.preserve = true
					t.Fatal("replacement path creation/handle settlement unknown:", err)
				}
				f.remember(t, endpoint.SocketPath)
			}
			if f.listener.pathsCurrent() {
				t.Fatal("changed native path still qualified")
			}
			// Dial the relocated ORIGINAL listener, not a replacement endpoint.
			// This demonstrates native accept-time refusal, rather than ENOENT or
			// a client-side dial refusal being mistaken for a dispatch gate.
			client := nativeConnectorDial(t, dialPath)
			nativeConnectorRejectedPipeline(t, client, testHello{Binding: endpoint.Binding, Token: endpoint.Token}, endpoint.Binding)
			nativeConnectorClose(t, f)
			if f.calls.Load() != 0 {
				t.Fatal("changed native path dispatched queued owner work")
			}
			for path, expected := range f.owned {
				info, err := os.Lstat(path)
				if err != nil || !os.SameFile(expected, info) {
					t.Fatalf("Close removed/replaced original or replacement evidence: %s", path)
				}
			}
		})
	}
}

func TestBindRefusal(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stage listenStage
	}{
		{"directory mode", listenRootQualify},
		{"no access", listenRootQualify},
		{"endpoint config", listenEndpointConfig},
		{"path too long", listenSocketListen},
		{"occupied", listenSocketAddressInUse},
		{"socket mode", listenSocketQualify},
		{"socket replaced", listenSocketQualify},
		{"directory replaced", listenEndpointConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent, err := os.MkdirTemp(socketParent, "bind-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(parent); err != nil {
					t.Error(err)
				}
			})
			root := filepath.Join(parent, "root")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			config := testConfig{Endpoint: testEndpoint{Binding: nativeBinding(), Token: strings.Repeat("a", 64)},
				Methods: map[string]envelope.Method{"computer.workspace.list": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) { return nil, nil }}}}.listener()
			path := filepath.Join(root, config.endpoint.Socket)
			switch tc.name {
			case "no access":
				if err := os.Chmod(root, 0); err != nil {
					t.Fatal(err)
				}
			case "directory mode":
				if err := os.Chmod(root, 0755); err != nil {
					t.Fatal(err)
				}
			case "endpoint config":
				config.endpoint.Valid = func(string, string) bool { return false }
			case "path too long":
				config.endpoint.Socket = strings.Repeat("s", 130)
			case "occupied":
				if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
					t.Fatal(err)
				}
			case "directory replaced":
				config.endpoint.Valid = func(string, string) bool {
					if err := os.Rename(root, root+"-original"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(root, 0700); err != nil {
						t.Fatal(err)
					}
					return false
				}
			}
			qualify := func(info os.FileInfo) bool {
				switch tc.name {
				case "socket replaced":
					if err := os.Rename(path, path+"-original"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
						t.Fatal(err)
					}
					return false
				case "socket mode":
					return false
				}
				return safeSocket(info)
			}
			listener, stage := bind(config, root, qualify)
			if listener != nil {
				listener.listener.Close()
				t.Fatal("unexpected listener")
			}
			if stage == listenSocketPermission && (tc.stage == listenSocketQualify || tc.name == "occupied") {
				t.Skip("socket creation denied")
			}
			if stage != tc.stage && !(tc.name == "path too long" && stage == listenSocketPathTooLong) {
				t.Fatalf("got %s, want %s", stage, tc.stage)
			}
			switch tc.name {
			case "occupied", "socket replaced":
				if data, err := os.ReadFile(path); err != nil || string(data) != "other" {
					t.Fatal("foreign content lost", err)
				}
			case "directory replaced":
				if _, err := os.Stat(root); err != nil {
					t.Fatal("replacement removed", err)
				}
			default:
				if _, err := os.Lstat(root); !os.IsNotExist(err) {
					t.Fatal("refusal left a directory", err)
				}
			}
		})
	}
}

// This pure check qualifies only the native fixture's config against the current
// validator. It creates no endpoints and supplies no native startup evidence.
func TestConnectorConfigNativePreflight(t *testing.T) {
	config := testConfig{
		Endpoint: testEndpoint{
			Binding:    nativeBinding(),
			SocketPath: socketParent + "/pending.sock",
			Token:      strings.Repeat("a", 64),
		},
		Methods: map[string]envelope.Method{
			"computer.workspace.list": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) { return nil, nil }},
		},
	}
	if validateListener(config.listener()) != nil {
		t.Fatal("native fixture config failed pure preflight")
	}
	config.Methods["computer.workspace.list"] = envelope.Method{}
	if validateListener(config.listener()) != errTestOwner {
		t.Fatal("missing handler changed preflight refusal classification")
	}
}

// Nil and already canceled contexts stop before entropy or endpoint IO.
func TestConnectorStartupContextDiagnostic(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{{"nil", nil}, {"canceled", canceled}} {
		t.Run(tc.name, func(t *testing.T) {
			listener, stage, err := listen(tc.ctx, ownedBy(nativeBinding()), nil, nil, nil)
			if listener != nil || stage != listenContext || stage.String() != "context" || err != errTestOwner {
				t.Fatal("context refusal changed private stage or exact sentinel")
			}
			listener, err = Listen(tc.ctx, ownedBy(nativeBinding()), nil, nil, nil)
			if listener != nil || err != errTestOwner {
				t.Fatal("public context refusal changed exact sentinel")
			}
		})
	}
}

// Synthetic errors only: no listener, network call, or retry is attempted.
func TestConnectorSocketFailureClassificationDoesNotDiscloseHostDetails(t *testing.T) {
	for _, tc := range []struct {
		err   error
		stage listenStage
		label string
	}{
		{syscall.EPERM, listenSocketPermission, "socket-listen-permission"},
		{syscall.EACCES, listenSocketPermission, "socket-listen-permission"},
		{syscall.ENAMETOOLONG, listenSocketPathTooLong, "socket-listen-path-too-long"},
		{syscall.EADDRINUSE, listenSocketAddressInUse, "socket-listen-address-in-use"},
		{errors.New("PRIVATE-PATH-CANARY"), listenSocketListen, "socket-listen"},
	} {
		err := &net.OpError{Op: "listen", Net: "unix", Err: &os.PathError{Op: "bind", Path: "/PRIVATE-PATH-CANARY", Err: tc.err}}
		stage := socketFailure(err)
		if stage != tc.stage || stage.String() != tc.label || strings.Contains(stage.String(), "PRIVATE-PATH-CANARY") {
			t.Fatalf("wrong safe category: %q", stage.String())
		}
	}
}

// The parent check, on real directories of this system: the shared temporary
// directory qualifies; an ordinary root directory and a sticky directory of the
// current user do not.
func TestStickyRootRequiresRootAndStickiness(t *testing.T) {
	own := filepath.Join(t.TempDir(), "sticky")
	if err := os.Mkdir(own, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(own, 0700|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		want bool
	}{{socketParent, true}, {"/usr", false}, {own, os.Getuid() == 0}} {
		info, err := os.Lstat(c.path)
		if err != nil {
			t.Fatal(err)
		}
		if stickyRoot(info) != c.want {
			t.Errorf("%s (%v) = %v", c.path, info.Mode(), !c.want)
		}
	}
	if stickyRoot(nil) || !qualifiedSocketParent() {
		t.Fatal("parent qualification")
	}
}

// sameUserPair is one accepted connection of a real socket this process dialed.
func sameUserPair(t *testing.T) *net.UnixConn {
	t.Helper()
	dir, err := os.MkdirTemp(socketParent, "farol-peer-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "peer.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	nativeConnectorDial(t, listener.Addr().String())
	if err := listener.SetDeadline(time.Now().Add(nativeConnectorWait)); err != nil {
		t.Fatal(err)
	}
	accepted, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = accepted.Close() })
	return accepted
}

// Only a peer named as the current user is admitted, on a real connection.
func TestAdmittedPeerRefusesAnyoneElse(t *testing.T) {
	connection := sameUserPair(t)
	current := uint32(os.Getuid())
	for name, c := range map[string]struct {
		uid         uint32
		named, want bool
	}{"current": {current, true, true}, "foreign": {current + 1, true, false}, "unnamed": {current, false, false}} {
		if got := admittedPeer(connection, func(int) (uint32, bool) { return c.uid, c.named }); got != c.want {
			t.Errorf("%s: admitted = %v", name, got)
		}
	}
}
