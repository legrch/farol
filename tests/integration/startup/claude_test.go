//go:build darwin || linux

package startup_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	wire "github.com/legrch/farol/gen/desktop/v1"
	role "github.com/legrch/farol/tests/support/role"
)

func observeLocal(s *session, phase string) {
	s.t.Helper()
	end := time.Now().Add(4 * time.Second)
	query := wire.ComputerClaudeObserveRequest{
		After:          "0",
		DeadlineMillis: strconv.FormatInt(end.UnixMilli(), 10),
	}
	for {
		current := answered[wire.ComputerClaudeState](s, "", "computer.claude.observe", query)
		if current.State == phase {
			return
		}
		if current.Code != nil || time.Now().After(end) {
			s.t.Fatal("waiting for", phase, current.State, code(current.Code))
		}
		query.After = current.Generation
	}
}

func grantLocal(s *session, folder, access string, enabled bool) {
	s.t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.launch.StateDirectory, "config.json"))
	var doc struct {
		Revision uint64
	}
	if err != nil {
		s.t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		s.t.Fatal(err)
	}
	revision := strconv.FormatUint(doc.Revision, 10)
	changed := answered[wire.SettingsDocumentAnswer](s, "grant-"+revision, "computer.settings.document.change", wire.SettingsDocumentChange{
		Kind:     "claude",
		Now:      "2026-12-23T00:00:00.000Z",
		Revision: &revision,
		Input:    fmt.Sprintf(`{"enabled":%t,"folders":[{"workspaceId":"%s","access":"%s"}],"commands":"none"}`, enabled, folder, access),
	})
	if changed.Status != "done" {
		s.t.Fatal(changed.Status, code(changed.Code))
	}
}

// The command and its private socket both run in this process. No desktop,
// shell, remote model or tunnel participates in this read.
func localClient(t *testing.T, folder string, writable bool) <-chan int {
	t.Helper()
	app, err := boot.New()
	if err != nil {
		t.Fatal(err)
	}
	in, send := io.Pipe()
	read, out := io.Pipe()
	done := make(chan int, 1)
	go func() {
		defer out.Close()
		defer in.Close()
		done <- app.Run([]string{"computer-mcp", "--local", "claude"}, in, out, io.Discard)
	}()
	t.Cleanup(func() {
		send.Close()
		read.Close()
	})
	lines := bufio.NewReader(read)
	call := func(id int, method, params string) string {
		t.Helper()
		if _, err := fmt.Fprintf(send, `{"jsonrpc":"2.0","id":%d,"method":"%s","params":%s}`+"\n", id, method, params); err != nil {
			t.Fatal(err)
		}
		line, err := lines.ReadString('\n')
		if err != nil || strings.Contains(line, `"error":`) {
			t.Fatal(method, err, line)
		}
		return line
	}
	call(1, "initialize", `{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"fixture","version":"1"}}`)
	listed := call(2, "tools/list", "{}")
	if !strings.Contains(listed, "computer_workspace_read") || strings.Contains(listed, "computer_workspace_write") != writable || strings.Contains(listed, "coding_task") || strings.Contains(listed, "computer_shell_start") {
		t.Fatal("wrong local tools", listed)
	}
	got := call(3, "tools/call", fmt.Sprintf(`{"name":"computer_workspace_read","arguments":{"workspaceId":"%s","relativePath":"notes.md"}}`, folder))
	if !strings.Contains(got, "checked local content") {
		t.Fatal(got)
	}
	return done
}

// recordedLocal waits for the finished row of one call of local Claude.
func recordedLocal(s *session, kind, file string) {
	s.t.Helper()
	end := time.Now().Add(4 * time.Second)
	for {
		shown := answered[wire.OperationLogSnapshotResponse](s, "", "operation.log.snapshot", wire.OperationLogSnapshotRequest{Writer: "desktop"})
		var rows []struct {
			Source  string
			Kind    string
			Outcome string
			Target  struct {
				RelativePath string
			}
		}
		if err := json.Unmarshal(shown.Entries, &rows); err != nil {
			s.t.Fatal(err)
		}
		for _, row := range rows {
			if row.Source == "Claude" && row.Kind == kind && row.Target.RelativePath == file && row.Outcome != "pending" {
				return
			}
		}
		if time.Now().After(end) {
			s.t.Fatal("no finished row of Claude", kind, rows)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// An engine with no live launch still answers the MCP handshake.
func refusedLocal(t *testing.T) {
	t.Helper()
	app, err := boot.New()
	if err != nil {
		t.Fatal(err)
	}
	input := io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n"))
	var result bytes.Buffer
	out := struct {
		io.Writer
		io.Closer
	}{
		Writer: &result,
		Closer: io.NopCloser(strings.NewReader("")),
	}
	status := app.Run([]string{"computer-mcp", "--local", "claude"}, input, out, io.Discard)
	if status != 1 || !strings.Contains(result.String(), "CLAUDE_LAUNCH_UNAVAILABLE") {
		t.Fatal(status, result.String())
	}
}

func TestClaudeOwnerLifecycle(t *testing.T) {
	launch := role.Mutable(t, role.First(t))
	t.Setenv("HOME", filepath.Dir(launch.Profile.Root))
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(launch.Profile.Root))
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	launch.StateDirectory = filepath.Join(config, "io.github.legrch.farol", "farol-state")
	if err := os.MkdirAll(launch.StateDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	chosen := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(chosen, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chosen, "notes.md"), []byte("checked local content"), 0600); err != nil {
		t.Fatal(err)
	}
	s, end := built(t, launch, "local-test")
	defer end()
	observeLocal(s, "off")
	before := approveToWrite(s, chosen)
	configFile := filepath.Join(launch.StateDirectory, "config.json")
	original, err := os.ReadFile(configFile)
	if err != nil || strings.Contains(string(original), `"claude"`) {
		t.Fatal("default profile gained a connector", err)
	}
	if _, err := os.Stat(filepath.Join(launch.StateDirectory, "secure-mcp-claude")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	grantLocal(s, before, "write", true)
	observeLocal(s, "ready")
	answered[wire.OperationLogLabelsResponse](s, "", "operation.log.labels", wire.OperationLogLabelsRequest{
		Workspaces: &[]wire.OperationLogWorkspace{{
			Id:    before,
			Label: "Project",
		}},
	})
	first := localClient(t, before, true)
	recordedLocal(s, "computer_workspace_read", "notes.md")
	grantLocal(s, before, "read", true)
	select {
	case <-first:
	case <-time.After(7 * time.Second):
		t.Fatal("old member survived reduction")
	}
	observeLocal(s, "ready")
	second := localClient(t, before, false)
	grantLocal(s, before, "read", false)
	observeLocal(s, "off")
	select {
	case <-second:
	case <-time.After(time.Second):
		t.Fatal("old member survived withdrawal")
	}
	refusedLocal(t)
	grantLocal(s, before, "read", true)
	observeLocal(s, "ready")
	third := localClient(t, before, false)
	pending, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := end(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-third:
	case <-time.After(time.Second):
		t.Fatal("local client survived shutdown")
	}

	// The saved choice exists before the desktop republishes the owner approval.
	launch = role.Next(launch, "2")
	launch.StartupMode = "fresh"
	launch.PreviousHostDrainConfirmed = false
	resumed, finish := built(t, launch, "local-restart")
	defer finish()
	answered[wire.CoreFreshStatus](resumed, "", "core.fresh.status", wire.Empty{})
	observeLocal(resumed, "off")
	waited := answered[wire.ComputerClaudeState](resumed, "", "computer.claude.observe", wire.ComputerClaudeObserveRequest{
		After:          "1",
		DeadlineMillis: strconv.FormatInt(time.Now().Add(150*time.Millisecond).UnixMilli(), 10),
	})
	if waited.State != "off" {
		t.Fatal("started before the owner's publication", waited.State, code(waited.Code))
	}
	refusedLocal(t)
	after, err := os.ReadFile(configFile)
	if err != nil || !bytes.Equal(after, pending) {
		t.Fatal("reopening rewrote the saved document", err)
	}
	publish(resumed)
	observeLocal(resumed, "ready")
	localClient(t, before, false)
	answered[wire.CoreFreshClosed](resumed, "close-restart", "core.fresh.close", wire.CoreFreshClose{})
}
