package container

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// A runtime that lacks a required owner offers no method at all.
func TestIncompleteRuntimeOffersNoMethods(t *testing.T) {
	chat := newChatComputerFixture(t)
	computer, _, _, _ := chat.computer(t)
	exchange, err := BrowserExchange(context.Background(), chat.ingress.Peer())
	if err != nil {
		t.Fatal(err)
	}
	for name, rt := range map[string]*container{"absent": nil, "zero": {}, "no ingress": {chats: chatOwners{conversations: chat.ingress, browser: exchange}}, "no browser": {chats: chatOwners{conversations: chat.ingress}, computers: computerOwners{ingress: computer}}, "no conversation": {chats: chatOwners{browser: exchange}, computers: computerOwners{ingress: computer}}} {
		if methods, err := rt.Methods(); methods != nil || err == nil || err.Error() != "native_runtime_unavailable" {
			t.Fatal(name, len(methods), err)
		}
	}
	var absent *container
	if err := absent.Close(); err != nil {
		t.Fatal("an absent runtime has nothing to release", err)
	}
}

// An endpoint over the launch root admits its members only: a call of a
// connection is refused until it joined with a prepared digest.
func TestTheProductEndpointServesMembersOfTheLaunchRootOnly(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(directory, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	launch, err := newLaunchOwners(directory)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	binding := wire.ComputerConnectorBinding{BuildId: "build", ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "connector-member", ConnectorGeneration: "1"}
	shared := map[string]envelope.Method{"computer.workspace.list": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{Status: "ok", Data: json.RawMessage(`{}`)}, nil
	}}}
	dial, err := DialConnector(launch.members())
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	listener, err := dial(ctx, binding, shared)
	if err != nil {
		cancel()
		t.Fatal("connector start failed; any partial endpoint is preserved", err)
	}
	endpoint := listener.Endpoint()
	t.Cleanup(func() {
		cancel()
		closing, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if err := listener.Close(closing); err != nil {
			t.Error("listener settlement unknown; preserve the connector root", err)
			return
		}
		root := filepath.Dir(endpoint.SocketPath)
		for _, name := range []string{endpoint.SocketPath, root} {
			if err := os.Remove(name); err != nil {
				t.Error("owned path not removable; preserve it", err)
				return
			}
		}
	})
	connection, err := net.Dial("unix", endpoint.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	send := func(value any) []byte {
		t.Helper()
		raw, err := json.Marshal(value)
		if err == nil {
			err = ipc.WriteFrame(connection, raw)
		}
		if err != nil {
			t.Fatal(err)
		}
		reply, err := ipc.ReadFrame(connection)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	send(wire.ComputerConnectorHello{Binding: binding, Token: endpoint.Token})
	sequence := 0
	call := func(method, operation string, body any) string {
		t.Helper()
		params := map[string]any{"body": body}
		if method != "core.handshake" {
			params["context"] = wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
		}
		if operation != "" {
			params["operationId"] = operation
		}
		sequence++
		var response wire.Response
		raw := send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params,
			"id": "desktop-call:00000000-0000-4000-8000-000000000000:" + string(rune('0'+sequence))})
		if err := json.Unmarshal(raw, &response); err != nil || response.Result == nil {
			t.Fatal(string(raw), err)
		}
		if response.Result.Code != nil {
			return response.Result.Status + " " + *response.Result.Code
		}
		return response.Result.Status
	}
	expect := func(got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	expect(call("core.handshake", "", wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: "build", ProfileId: "profile"}), "ok")
	expect(call("computer.workspace.list", "", struct{}{}), "refused COMPUTER_MCP_MEMBER_UNJOINED")
	digest := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	now, err := launch.lifetime.Proof(ctx, app.ProofQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := launch.lifetime.Prepare(ctx, app.PrepareCommand{Digest: digest, Seen: now.Revision}); err != nil {
		t.Fatal(err)
	}
	expect(call("computer.member.join", "", wire.ComputerMemberJoin{Digest: digest}), "ok")
	expect(call("computer.workspace.list", "", struct{}{}), "ok")
}
