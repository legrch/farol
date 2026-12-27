//go:build darwin || linux

package engine

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// mcpClient is the far end of the model's side: one JSON-RPC message a line, to
// the command the stand-in runs.
type mcpClient struct {
	t      *testing.T
	stream net.Conn
	lines  *bufio.Reader
	// contract is the launch file of the command line, which names its process.
	contract string
}

func (c *mcpClient) send(message map[string]any) {
	c.t.Helper()
	message["jsonrpc"] = "2.0"
	raw, err := json.Marshal(message)
	must(c.t, err)
	_, err = c.stream.Write(append(raw, '\n'))
	must(c.t, err)
}

// answer is the next response, which has to be that of this request.
func (c *mcpClient) answer(id int) json.RawMessage {
	c.t.Helper()
	line, err := c.lines.ReadBytes('\n')
	must(c.t, err)
	var response struct {
		ID            int
		Result, Error json.RawMessage
	}
	must(c.t, json.Unmarshal(line, &response))
	if response.ID != id || response.Error != nil || response.Result == nil {
		c.t.Fatalf("the answer to %d: %s", id, line)
	}
	return response.Result
}

// tool calls one tool and answers its text and whether it was refused.
func (c *mcpClient) tool(id int, name string, arguments map[string]any) (string, bool) {
	c.t.Helper()
	c.send(map[string]any{"id": id, "method": "tools/call", "params": map[string]any{"name": name, "arguments": arguments}})
	var result struct {
		IsError bool
		Content []struct{ Text string }
	}
	must(c.t, json.Unmarshal(c.answer(id), &result))
	var text strings.Builder
	for _, part := range result.Content {
		text.WriteString(part.Text)
	}
	return text.String(), result.IsError
}

// modelClient starts a connector whose client runs its MCP command, and requires
// that the command is the engine's own and that it serves.
func modelClient(t *testing.T) (*fixture, *engine, *mcpClient) {
	t.Helper()
	fx := newFixture(t)
	fx.write(t, "workspace/notes.md", "engine notes\n")
	target := fx.write(t, "outside/plain.txt", "text outside the folder\n")
	// A link out of the folder is a path the server takes and the engine refuses.
	must(t, os.Symlink(target, filepath.Join(fx.workspace, "leak.txt")))
	fx.write(t, "home/"+mcpName, "")
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.push(client, false)
	e.choose(client)
	e.connects("connect")

	var address string
	until(t, "the client's MCP side", func() bool {
		log, err := os.ReadFile(filepath.Join(fx.home, "tunnel-client.log"))
		must(t, err)
		_, after, found := strings.Cut(string(log), "\n"+bridgesPrefix)
		address, _, _ = strings.Cut(after, "\n")
		return found && strings.Contains(after, "\n")
	})
	stream, err := net.Dial("tcp", address)
	must(t, err)
	t.Cleanup(func() { _ = stream.Close() })
	must(t, stream.SetDeadline(time.Now().Add(answerBound)))
	contracts := fx.contracts(t)
	c := &mcpClient{t: t, stream: stream, lines: bufio.NewReader(stream), contract: contracts[len(contracts)-1]}

	c.send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18",
		"capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "stand-in", "version": "1.0.0"}}})
	c.answer(1)
	c.send(map[string]any{"method": "notifications/initialized"})

	// The line, word for word: this engine, its command and the launch file.
	log, err := os.ReadFile(filepath.Join(fx.home, "tunnel-client.log"))
	must(t, err)
	_, after, _ := strings.Cut(string(log), " --mcp-command ")
	line, _, _ := strings.Cut(after, "\n")
	program, rest, _ := strings.Cut(strings.TrimPrefix(line, "'"), "' ")
	if rest != "'computer-mcp' '--launch-contract' '"+c.contract+"'" || resolved(t, program) != resolved(t, binary) {
		t.Fatalf("the MCP command: %s", line)
	}
	running := c.processes()
	if !slices.ContainsFunc(running, func(command string) bool { return strings.HasPrefix(command, program+" computer-mcp ") }) {
		t.Fatalf("the MCP process: %q", running)
	}
	return fx, e, c
}

func resolved(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	must(t, err)
	return real
}

// processes are the command lines that name this connector's launch file: the
// MCP process and a shell that stayed before it.
func (c *mcpClient) processes() []string {
	c.t.Helper()
	table, err := exec.Command("/bin/ps", "-axww", "-o", "pid=,command=").Output()
	must(c.t, err)
	var found []string
	for line := range strings.Lines(string(table)) {
		id, command, _ := strings.Cut(strings.TrimSpace(line), " ")
		if pid, err := strconv.Atoi(id); err == nil && pid != os.Getpid() && strings.Contains(command, c.contract) {
			found = append(found, strings.TrimSpace(command))
		}
	}
	return found
}

// ended waits for the end of the command's output and of its processes.
func (c *mcpClient) ended() {
	c.t.Helper()
	// The end of a killed client may come as a reset.
	_, _ = io.Copy(io.Discard, c.lines)
	until(c.t, "the end of the MCP process", func() bool { return len(c.processes()) == 0 })
}

// The line the engine configures is run as the vendor's client runs it, with
// no Electron and no node. The server reads a file of the approved folder and
// refuses one outside it, and the owner's Stop leaves neither the client nor the
// server.
func TestTheConfiguredMCPCommandServesTheApprovedFolderAndEndsWithTheConnector(t *testing.T) {
	t.Parallel()
	fx, e, c := modelClient(t)
	c.send(map[string]any{"id": 2, "method": "tools/list"})
	if listed := string(c.answer(2)); !strings.Contains(listed, `"computer_workspace_read"`) {
		t.Fatalf("the tools: %s", listed)
	}
	if text, refused := c.tool(3, "computer_workspace_bootstrap", map[string]any{"workspaceId": fx.folder, "relativeDirectory": "."}); refused {
		t.Fatal("bootstrap:", text)
	}
	if text, refused := c.tool(4, "computer_workspace_read", map[string]any{"workspaceId": fx.folder, "relativePath": "notes.md"}); refused || !strings.Contains(text, "engine notes") {
		t.Fatal("read:", refused, text)
	}
	if text, refused := c.tool(5, "computer_workspace_read", map[string]any{"workspaceId": fx.folder, "relativePath": "leak.txt"}); !refused ||
		!strings.Contains(text, "WORKSPACE_PATH_REFUSED") || strings.Contains(text, "outside the folder") {
		t.Fatal("a read out of the folder:", refused, text)
	}
	if got := e.stops("stop"); got != "done" {
		t.Fatal("the stop of the connector:", got)
	}
	gone(t, fx.runs(t)[0])
	c.ended()
}

// An engine that is stopped with a call under way leaves no MCP process. The
// engine is held still, so that the call cannot be answered, and then ends: by a
// kill, or with its desktop gone, which it finds once it runs again.
func TestAnEngineStoppedDuringAnMCPCallLeavesNoMCPProcess(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]func(*testing.T, *engine){
		"killed": func(t *testing.T, e *engine) { e.kill(t) },
		"its desktop gone": func(t *testing.T, e *engine) {
			e.ended = true
			must(t, e.input.Close())
			must(t, e.command.Process.Signal(syscall.SIGCONT))
			select {
			case <-e.exited:
			case <-time.After(answerBound):
				t.Fatal("the engine did not leave")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx, e, c := modelClient(t)
			must(t, e.command.Process.Signal(syscall.SIGSTOP))
			// Also for a case that fails: a held engine would not end.
			t.Cleanup(func() { _ = e.command.Process.Signal(syscall.SIGCONT) })
			c.send(map[string]any{"id": 2, "method": "tools/call", "params": map[string]any{"name": "computer_workspace_read",
				"arguments": map[string]any{"workspaceId": fx.folder, "relativePath": "notes.md"}}})
			// The server read the call before it answers what came after it.
			c.send(map[string]any{"id": 3, "method": "ping"})
			c.answer(3)
			stop(t, e)
			gone(t, fx.runs(t)[0])
			c.ended()
		})
	}
}
