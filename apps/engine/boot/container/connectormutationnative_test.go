//go:build darwin || linux

package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/tests/support/taskfixture"
	"github.com/legrch/farol/tests/support/temporary"
)

// Real normal Go composition, private Darwin socket, journal and filesystem.
// Workspace approval and the inherited-host open call are explicit fixtures.
// This test launches no app/child/provider and does not qualify Electron/MCP or
// host retirement. Only its own disposable roots are used.
type nativeMutationPeer struct {
	stream net.Conn
	opened wire.ComputerConnectorOpened
	next   int
}

func openNativeMutationPeer(t *testing.T, runtime *container, publication wire.ComputerAuthorityPublication, suffix string) *nativeMutationPeer {
	t.Helper()
	opened, err := viewConnector(runtime).Open(context.Background(), "open-"+suffix, wire.ComputerConnectorOpen{Publication: publication, RuntimeId: "runtime-" + suffix, ConnectorGeneration: suffix, LaunchDigest: strings.Repeat("b", 64)})
	if err != nil {
		t.Fatal("native connector open failed", err)
	}
	root := filepath.Dir(opened.Endpoint.SocketPath)
	rootInfo, err := os.Lstat(root)
	if err != nil {
		t.Fatal(err)
	}
	socketInfo, err := os.Lstat(opened.Endpoint.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(root) != temporary.Parent() || !strings.HasPrefix(filepath.Base(root), "farol-mcp-") {
		t.Fatal("unexpected owned socket root")
	}
	t.Cleanup(func() {
		// Close the exact selected owner before test-owned unlink. Changed or
		// failed roots remain evidence; no glob or stale cleanup is performed.
		if current, err := (session.Stops{Sessions: runtime.computer().connector.Service}).CurrentStopBinding(context.Background()); err == nil && current.RuntimeID == opened.Endpoint.Binding.RuntimeId &&
			current.BackendGeneration == opened.Endpoint.Binding.BackendGeneration && current.ConnectorGeneration == opened.Endpoint.Binding.ConnectorGeneration {
			if _, err := viewConnector(runtime).Close(context.Background(), "close-"+suffix, wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding}); err != nil {
				t.Error(err)
				return
			}
		}
		if t.Failed() {
			return
		}
		a, e1 := os.Lstat(root)
		b, e2 := os.Lstat(opened.Endpoint.SocketPath)
		if e1 != nil || e2 != nil || !os.SameFile(a, rootInfo) || !os.SameFile(b, socketInfo) {
			t.Error("native socket cleanup identity changed")
			return
		}
		if err := os.Remove(opened.Endpoint.SocketPath); err != nil {
			t.Error(err)
			return
		}
		if err := os.Remove(root); err != nil {
			t.Error(err)
		}
	})
	stream, err := net.DialTimeout("unix", opened.Endpoint.SocketPath, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	if err := stream.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	writeNativeMutationJSON(t, stream, wire.ComputerConnectorHello{Binding: opened.Endpoint.Binding, Token: opened.Endpoint.Token})
	raw, err := ipc.ReadFrame(stream)
	var ack wire.ComputerConnectorBinding
	if err != nil || json.Unmarshal(raw, &ack) != nil || ack != opened.Endpoint.Binding {
		t.Fatal("native socket auth failed")
	}
	hello, _ := json.Marshal(wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: opened.Endpoint.Binding.BuildId, ProfileId: opened.Endpoint.Binding.ProfileId})
	writeNativeMutationJSON(t, stream, wire.Request{Jsonrpc: "2.0", Id: taskfixture.WireTestID(1), Method: "core.handshake", Params: wire.Call{Body: hello}})
	raw, err = ipc.ReadFrame(stream)
	var response wire.Response
	var identity wire.Identity
	if err != nil || wire.Validate("Response", raw) != nil || json.Unmarshal(raw, &response) != nil || response.Result == nil || response.Result.Status != "ok" || json.Unmarshal(response.Result.Data, &identity) != nil {
		t.Fatal("native handshake failed")
	}
	for _, name := range []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.mutation.read"} {
		if !slices.Contains(identity.Capabilities, name) {
			t.Fatal("normal Go runtime omitted mutation route", name)
		}
	}
	return &nativeMutationPeer{stream: stream, opened: *opened, next: 1}
}

func writeNativeMutationJSON(t *testing.T, stream net.Conn, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := ipc.WriteFrame(stream, raw); err != nil {
		t.Fatal(err)
	}
}

func (p *nativeMutationPeer) call(t *testing.T, method, operation string, body any) *wire.Outcome {
	t.Helper()
	p.next++
	id := taskfixture.WireTestID(p.next)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	bound := wire.Context{ProfileId: p.opened.Endpoint.Binding.ProfileId, BackendGeneration: p.opened.Endpoint.Binding.BackendGeneration}
	params := wire.Call{Context: &bound, Body: raw}
	if operation != "" {
		params.OperationId = &operation
	}
	writeNativeMutationJSON(t, p.stream, wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: params})
	raw, err = ipc.ReadFrame(p.stream)
	var reply wire.Response
	if err != nil || wire.Validate("Response", raw) != nil || json.Unmarshal(raw, &reply) != nil || reply.Result == nil || reply.Result.RequestId != id || reply.Result.Context != bound || (reply.Result.OperationId == nil) != (operation == "") || operation != "" && *reply.Result.OperationId != operation {
		t.Fatal("native reply lost correlation", err)
	}
	return reply.Result
}

// launchState is a private state directory for the launch root of one native
// runtime.
func launchState(t *testing.T) string {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = errors.Join(os.Chmod(directory, 0o700), os.MkdirAll(computerAuthority(directory), 0o700))
	}
	if err != nil {
		t.Fatal(err)
	}
	return directory
}

// nativeContract is the digest of the launch contract of one connection. A real
// contract names its connection, so a later launch never brings the digest of an
// earlier one, which stays revoked.
func nativeContract(connectorGeneration string) string {
	sum := sha256.Sum256([]byte(connectorGeneration))
	return hex.EncodeToString(sum[:])
}

func prepareNativeLaunch(t *testing.T, runtime *container, connectorGeneration string) {
	t.Helper()
	now, err := runtime.launch.lifetime.Proof(context.Background(), app.ProofQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.launch.lifetime.Prepare(context.Background(), app.PrepareCommand{Digest: nativeContract(connectorGeneration), Seen: now.Revision}); err != nil {
		t.Fatal(err)
	}
}

// join makes the connection a member of the launch root, which its first call
// has to do.
func (p *nativeMutationPeer) join(t *testing.T) *nativeMutationPeer {
	t.Helper()
	if out := p.call(t, "computer.member.join", "", wire.ComputerMemberJoin{Digest: nativeContract(p.opened.Endpoint.Binding.ConnectorGeneration)}); out.Status != "ok" {
		t.Fatal("native member refused", out.Status, out.Code)
	}
	return p
}
