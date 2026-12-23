//go:build darwin || linux

package engine

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// recorder is the writer name of the MCP adapter's log rows.
const recorder = "1790000000000-00000000-0000-4000-8000-000000000001"

// row is one row of the operations log as the adapter writes it after a call:
// the tool, the path and the outcome, never what was read or written.
func row(t *testing.T, id int, kind, relative string) json.RawMessage {
	t.Helper()
	target := map[string]any{}
	if relative != "" {
		target["relativePath"] = relative
	}
	raw, err := json.Marshal(map[string]any{"id": fmt.Sprintf("00000000-0000-4000-8000-%012d", id), "at": time.Now().UnixMilli(),
		"source": "ChatGPT", "kind": kind, "target": target, "outcome": "done", "code": nil, "durationMs": 1})
	must(t, err)
	return raw
}

// cutOff requires that a request sent after the Stop is not served: the socket
// is closed, or the engine refuses it.
func (c *connector) cutOff(method string, body any, operation string) {
	c.t.Helper()
	c.count++
	raw, err := json.Marshal(body)
	must(c.t, err)
	request := wire.Request{Jsonrpc: "2.0", Id: fmt.Sprintf("desktop-call:c0000000-0000-4000-8000-000000000001:%d", c.count), Method: method,
		Params: wire.Call{Context: c.context, Body: raw}}
	if operation != "" {
		request.Params.OperationId = &operation
	}
	frame, err := json.Marshal(request)
	must(c.t, err)
	must(c.t, c.stream.SetWriteDeadline(time.Now().Add(answerBound)))
	if ipc.WriteFrame(c.stream, frame) != nil {
		return
	}
	select {
	case response, open := <-c.responses:
		if open && response.Result != nil && response.Result.Status == "ok" {
			c.t.Fatalf("%s was served after the Stop: %s", method, response.Result.Data)
		}
	case <-time.After(answerBound):
		c.t.Fatalf("%s: neither refused nor cut off", method)
	}
}

// One connector session from Connect to Stop: the tunnel over the stand-in, a
// tool call of each kind, the rows the adapter records, the Stop, and nothing
// served afterwards. No log or journal of it holds file contents.
func TestAConnectorSessionIsServedRecordedAndStopped(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	file := fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	published := e.approve(fx.workspace, "write")
	e.ok("operation.log.labels", wire.OperationLogLabelsRequest{
		Workspaces: &[]wire.OperationLogWorkspace{{Id: workspaceID, Label: "Project"}}}, "")
	client := fx.standIn(t)
	e.serveTunnel(client, published.Generation)
	c := e.connect(published, "runtime-session")

	// One call of each kind, each recorded as the adapter records it.
	var rows []wire.OperationLogItem
	record := func(kind, relative string) {
		workspace := workspaceID
		rows = append(rows, wire.OperationLogItem{WorkspaceId: &workspace, Entry: row(t, len(rows)+1, kind, relative)})
	}
	c.discover()
	record("computer_workspace_catalogue", "")
	if got := c.read("status.txt"); got.Text != before {
		t.Fatalf("read: %q", got.Text)
	}
	record("computer_workspace_read", "status.txt")
	found := c.ok("computer.workspace.search", c.target(map[string]any{"workspaceId": workspaceID, "relativePath": ".", "pattern": "draft"}), "")
	if !strings.Contains(string(found.Data), "status.txt") {
		t.Fatalf("search: %s", found.Data)
	}
	record("computer_workspace_search", "")
	completed(t, c.ok("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation), "status.txt")
	content(t, file, after)
	record("computer_workspace_edit", "status.txt")
	// A row that carries contents is not kept.
	leaking := json.RawMessage(strings.Replace(string(row(t, 90, "computer_workspace_read", "status.txt")), `"target":{`, `"target":{"content":"status = published",`, 1))
	workspace := workspaceID
	kept := data[wire.OperationLogAppendResponse](t, "OperationLogAppendResponse", c.ok("operation.log.append",
		wire.OperationLogAppendRequest{Writer: recorder, Entries: append(rows, wire.OperationLogItem{WorkspaceId: &workspace, Entry: leaking})}, ""))
	if strings.Join(kept.Entries, " ") != "kept kept kept kept refused" {
		t.Fatalf("appended: %v", kept.Entries)
	}

	// The desktop's Stop: the tunnel first, then the session.
	stopped := e.job("computer.tunnel.stop", "tunnel-stop", wire.Empty{})
	if stopped.Status != "ok" {
		t.Fatalf("stop: %s %s", stopped.Status, value(stopped.Code))
	}
	if seen := e.observe(wire.ComputerTunnelObserve{}); seen.State.Running || seen.State.Unresolved || seen.State.Stops != "1" {
		t.Fatalf("the tunnel after Stop: %+v", seen.State)
	}
	e.close(c, "close-session")
	if stayed := fx.markers(t); len(stayed) != 0 {
		t.Fatalf("a member that left has a marker: %v", stayed)
	}
	must(t, os.WriteFile(file, []byte(before), 0600))
	c.cutOff("computer.workspace.read", c.target(map[string]any{"workspaceId": workspaceID, "relativePath": "status.txt"}), "")
	c.cutOff("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), "edit-after-stop")
	content(t, file, before)
	if again, err := net.Dial("unix", c.opened.Endpoint.SocketPath); err == nil {
		_ = again.Close()
		t.Fatal("the stopped session still accepts a connection")
	}

	// The log the desktop shows names each call, the folder and the path.
	shown := data[wire.OperationLogSnapshotResponse](t, "OperationLogSnapshotResponse",
		e.ok("operation.log.snapshot", wire.OperationLogSnapshotRequest{Writer: recorder}, ""))
	var entries []struct {
		ID, Kind, Outcome string
		Target            struct{ Workspace, RelativePath string }
	}
	must(t, json.Unmarshal(shown.Entries, &entries))
	calls := map[string]string{}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Kind, "computer_workspace_") {
			calls[entry.Kind] = entry.Target.Workspace + "/" + entry.Target.RelativePath
		}
	}
	for kind, want := range map[string]string{"computer_workspace_catalogue": "Project/", "computer_workspace_read": "Project/status.txt",
		"computer_workspace_search": "Project/", "computer_workspace_edit": "Project/status.txt"} {
		if calls[kind] != want {
			t.Errorf("%s reads %q, want %q in %s", kind, calls[kind], want, shown.Entries)
		}
	}
	if strings.Contains(string(shown.Entries), "status = ") {
		t.Fatalf("the log shows file contents: %s", shown.Entries)
	}
	said, err := os.ReadFile(fx.home + "/tunnel-client.log")
	must(t, err)
	// The client is given a closed environment and only the three commands.
	// The client reads the saved key itself, from the file the engine names.
	if strings.Contains(string(said), key) {
		t.Fatalf("the key reached the client's command line:\n%s", said)
	}
	for _, want := range []string{"init --force", "--tunnel-id tunnel_journey", "--control-plane-api-key-ref file:", "run --profile farol",
		"environment HOME,LANG,LC_ALL,NO_COLOR,PATH,TERM,TMPDIR,TUNNEL_CLIENT_STATE_DIR\n"} {
		if !strings.Contains(string(said), want) {
			t.Fatalf("the stand-in was not asked %q:\n%s", want, said)
		}
	}
	e.stop(t)
	// The file is the test's own copy of the first contents again.
	fx.absent(t, "status = draft", "status = published")
}
