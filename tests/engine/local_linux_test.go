//go:build linux

package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// installed moves the state directory to where the program of local Claude looks
// for it: below the home of its user.
func (fx *fixture) installed(t *testing.T) {
	t.Helper()
	config := filepath.Join(fx.home, ".config", "io.github.legrch.farol")
	must(t, os.MkdirAll(config, 0700))
	state := filepath.Join(config, "farol-state")
	must(t, os.Rename(fx.state, state))
	fx.state, fx.profile = state, filepath.Join(state, filepath.Base(fx.profile))
}

// allowClaude saves the owner's choice for Claude in the first folder and waits
// until its connection is open.
func allowClaude(e *engine, commands string) {
	e.t.Helper()
	var saved struct {
		Revision uint64
	}
	must(e.t, json.Unmarshal(e.fx.saved(e.t), &saved))
	revision := strconv.FormatUint(saved.Revision, 10)
	input, err := json.Marshal(map[string]any{
		"enabled":  true,
		"folders":  []map[string]any{{"workspaceId": e.fx.folder, "access": "write"}},
		"commands": commands,
	})
	must(e.t, err)
	e.document(e.ok("computer.settings.document.change", wire.SettingsDocumentChange{
		Kind:     "claude",
		Now:      time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Revision: &revision,
		Input:    string(input),
	}, "claude-"+commands))
	after := "0"
	for deadline := time.Now().Add(answerBound); ; {
		now := data[wire.ComputerClaudeState](e.t, "ComputerClaudeState", e.ok("computer.claude.observe", wire.ComputerClaudeObserveRequest{
			After:          after,
			DeadlineMillis: strconv.FormatInt(time.Now().Add(time.Second).UnixMilli(), 10),
		}, ""))
		if now.State == "ready" {
			return
		}
		if now.Code != nil || time.Now().After(deadline) {
			e.t.Fatalf("Claude's connection did not open: %s %s", now.State, value(now.Code))
		}
		after = now.Generation
	}
}

// toolNames are what the MCP process lists.
func (c *chat) toolNames() (names []string) {
	c.t.Helper()
	var listed struct {
		Tools []struct {
			Name string
		}
	}
	must(c.t, json.Unmarshal(c.model.ask(c.t, "tools/list", map[string]any{}), &listed))
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// claudeWithCommands is local Claude at work in the first folder, where the
// owner allows it commands.
func claudeWithCommands(t *testing.T) *chat {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("NOT RUN: the fence refuses root")
	}
	fx := newFixture(t)
	fx.installed(t)
	e := fx.start(t)
	e.publish("publish")
	e.approve(fx.workspace, "write")
	allowCommands(e)
	allowClaude(e, "workspace")
	return &chat{
		t:       t,
		e:       e,
		fx:      fx,
		model:   greets(t, fx, "--local", "claude"),
		folder:  fx.folder,
		waiting: map[int]string{},
		replies: map[int]json.RawMessage{},
		calls:   map[string]int{},
		bytes:   map[string]int{},
		largest: map[string]int{},
		seen:    map[string]bool{},
	}
}

// A desktop that is gone sends no Quit. The engine still confirms the end of the
// command under way and leaves cleanly, and the next one starts.
func TestTheDesktopVanishesWhileClaudesCommandRuns(t *testing.T) {
	t.Parallel()
	c := claudeWithCommands(t)
	if started, _ := c.starts("sleep 60", false); started.Status != "ok" {
		t.Fatalf("the command did not start: %s", started.raw)
	}
	c.e.end(t)
	c.fx.start(t).end(t)
}

// Claude Code on this computer runs, reads and cancels commands in a folder once
// the owner allows them, and nothing of Full access. Activity shows its calls.
// When the owner takes the commands back its process ends, and the next one has
// none.
func TestLocalClaudeRunsCommandsInItsFolder(t *testing.T) {
	t.Parallel()
	c := claudeWithCommands(t)
	e, fx := c.e, c.fx
	commands := []string{"computer_shell_start", "computer_shell_read", "computer_shell_cancel"}
	names := c.toolNames()
	for _, name := range commands {
		if !slices.Contains(names, name) {
			t.Error("not offered:", name)
		}
	}
	for _, name := range []string{"computer_shell_list", "computer_shell_input", "coding_task_create"} {
		if slices.Contains(names, name) {
			t.Error("offered to local Claude:", name)
		}
	}
	ended, text := c.runs("echo made > made.txt; cat made.txt; exit 3", true)
	if ended.Status != "ok" || fmt.Sprint(ended.Data["exitCode"]) != "3" || text != "made\n" {
		t.Fatalf("the command: %q %s", text, ended.raw)
	}
	content(t, filepath.Join(fx.workspace, "made.txt"), "made\n")
	_, sleeping := c.starts("sleep 60", false)
	sleeping["cancelOperationId"] = c.id()
	if c.call("computer_shell_cancel", sleeping).Status != "ok" {
		t.Fatal("the cancel was refused")
	}

	want := slices.Clone(commands)
	until(t, "the finished rows of Claude's calls", func() bool {
		shown := data[wire.OperationLogSnapshotResponse](t, "OperationLogSnapshotResponse",
			e.ok("operation.log.snapshot", wire.OperationLogSnapshotRequest{Writer: "desktop"}, ""))
		var rows []struct {
			Source  string
			Kind    string
			Outcome string
		}
		must(t, json.Unmarshal(shown.Entries, &rows))
		for _, row := range rows {
			if row.Source == "Claude" && row.Outcome == "done" {
				want = slices.DeleteFunc(want, func(kind string) bool { return kind == row.Kind })
			}
		}
		return len(want) == 0
	})

	allowClaude(e, "none")
	c.left()
	c.model = greets(t, fx, "--local", "claude")
	names = c.toolNames()
	if !slices.Contains(names, "computer_workspace_read") || slices.ContainsFunc(commands, func(name string) bool { return slices.Contains(names, name) }) {
		t.Fatal("the tools without commands:", names)
	}
}
