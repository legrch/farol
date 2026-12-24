//go:build linux

// One conversation of ChatGPT with the bundled Computer MCP process over the
// real engine: each journey asks as a model would, from what the answers before
// it said. The calls and bytes of each journey are logged under -v.
package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// thought is the model's own time between two looks at a running command: far
// shorter than a real one, so what it costs in calls is understated.
const thought = 200 * time.Millisecond

type chat struct {
	t       *testing.T
	e       *engine
	fx      *fixture
	model   *model
	ids     int
	journey string
	order   []string
	calls   map[string]int
	bytes   map[string]int
	largest map[string]int
	seen    map[string]bool
}

type said struct {
	Status, Code, Message string
	Data                  map[string]any
	raw                   string
}

func (s said) text(name string) string {
	value, _ := s.Data[name].(string)
	return value
}

func (c *chat) begins(journey string) {
	c.journey = journey
	c.order = append(c.order, journey)
}

func (c *chat) call(tool string, arguments map[string]any) said {
	c.t.Helper()
	raw := c.model.ask(c.t, "tools/call", map[string]any{"name": tool, "arguments": arguments})
	c.calls[c.journey]++
	c.bytes[c.journey] += len(raw)
	c.largest[c.journey] = max(c.largest[c.journey], len(raw))
	var reply struct {
		Structured said `json:"structuredContent"`
		Content    []struct{ Text string }
	}
	must(c.t, json.Unmarshal(raw, &reply))
	out := reply.Structured
	out.raw = string(raw)
	// What the bridge matched the answer to its own call by stays there.
	for _, echo := range []string{"ownerId", "sessionId", "participantId", "execution", "callId", "origin"} {
		if _, sent := out.Data[echo]; sent && strings.HasPrefix(tool, "computer_") {
			c.t.Fatalf("%s: the answer carries %s: %s", tool, echo, raw)
		}
	}
	if out.Status == "" && len(reply.Content) > 0 {
		out.Message = reply.Content[0].Text
	}
	asked, _ := json.Marshal(arguments)
	data, _ := json.Marshal(out.Data)
	if !c.seen[tool+out.Status+out.Code] {
		c.seen[tool+out.Status+out.Code] = true
		c.t.Logf("FIRST %s: %s", tool, raw)
	}
	c.t.Logf("%s | %s %s -> %d B %s %s %q %s", c.journey, strings.TrimPrefix(tool, "computer_"), clip(string(asked), 120), len(raw), out.Status, out.Code, out.Message, clip(string(data), 260))
	return out
}

func clip(text string, to int) string {
	if len(text) <= to {
		return text
	}
	return text[:to] + "..."
}

func (c *chat) id() string {
	c.ids++
	return fmt.Sprintf("00000000-0000-4000-9000-%012d", c.ids)
}

func (c *chat) at(path string, extra map[string]any) map[string]any {
	out := map[string]any{"workspaceId": c.fx.folder, "relativePath": path}
	for name, value := range extra {
		out[name] = value
	}
	return out
}

func (c *chat) write(path, content string) said {
	c.t.Helper()
	return c.call("computer_workspace_write", c.at(path, map[string]any{"operationId": c.id(), "content": content, "expectedSha256": nil}))
}

func (c *chat) read(path string) said {
	c.t.Helper()
	return c.call("computer_workspace_read", c.at(path, nil))
}

func (c *chat) edit(path, sha, old, replacement string) said {
	c.t.Helper()
	return c.call("computer_workspace_edit", c.at(path, map[string]any{"operationId": c.id(), "expectedSha256": sha,
		"edits": []map[string]any{{"oldText": old, "newText": replacement}}}))
}

func (c *chat) starts(command string, write bool) (said, map[string]any) {
	c.t.Helper()
	operation := c.id()
	started := c.call("computer_shell_start", map[string]any{"operationId": operation, "workspaceId": c.fx.folder,
		"relativeCwd": ".", "command": command, "write": write})
	return started, map[string]any{"operationId": operation, "handle": started.text("handle")}
}

// follows reads a command from where the last answer stopped until it ended and
// nothing is left, and returns what it wrote.
func (c *chat) follows(target map[string]any) (said, string) {
	c.t.Helper()
	var out strings.Builder
	offset := 0
	for deadline := time.Now().Add(answerBound); ; {
		arguments := map[string]any{"operationId": target["operationId"], "handle": target["handle"], "stdoutOffset": offset}
		read := c.call("computer_shell_read", arguments)
		if read.Status != "ok" {
			return read, out.String()
		}
		out.WriteString(read.text("stdout"))
		offset, _ = strconv.Atoi(read.text("stdoutNext"))
		total, _ := strconv.Atoi(read.text("stdoutBytes"))
		if read.text("state") != "running" && offset >= total {
			return read, out.String()
		}
		if time.Now().After(deadline) {
			c.t.Fatal("the command did not end")
		}
		time.Sleep(thought)
	}
}

func (c *chat) runs(command string, write bool) (said, string) {
	c.t.Helper()
	started, target := c.starts(command, write)
	if target["handle"] == "" {
		return started, ""
	}
	return c.follows(target)
}

func TestAChatsJourneys(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("NOT RUN: the fence refuses root")
	}
	node, err := exec.LookPath("node")
	must(t, err)
	bundle := filepath.Join(t.TempDir(), "computer-mcp.cjs")
	built := exec.Command(node, filepath.Join("tests", "engine", "testdata", "soak-mcp.mjs"), bundle)
	built.Dir = filepath.Join("..", "..")
	if out, err := built.CombinedOutput(); err != nil {
		t.Fatalf("bundle the MCP process: %v\n%s", err, out)
	}
	fx := newFixture(t)
	fx.write(t, "outside.txt", "SECRET-VALUE\n")
	e := fx.start(t)
	e.publish("publish")
	e.approve(fx.workspace, "write")
	allowCommands(e)
	client := fx.standIn(t)
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	c := &chat{t: t, e: e, fx: fx, model: speaks(t, fx, node, bundle), calls: map[string]int{}, bytes: map[string]int{}, largest: map[string]int{}, seen: map[string]bool{}}
	began := time.Now()
	defer func() {
		for _, journey := range c.order {
			t.Logf("TABLE %s: %d calls, %d bytes, largest %d", journey, c.calls[journey], c.bytes[journey], c.largest[journey])
		}
		t.Logf("TABLE all journeys in %s", time.Since(began).Round(100*time.Millisecond))
	}()

	c.begins("start")
	c.call("computer_workspace_catalogue", map[string]any{})
	c.call("computer_workspace_bootstrap", map[string]any{"workspaceId": fx.folder, "relativeDirectory": "."})
	c.call("computer_workspace_list", c.at(".", nil))

	c.begins("new project")
	files := map[string]string{"README.md": "# Sample\n", "package.json": "{\"name\": \"sample\"}\n", ".gitignore": "out/\n"}
	for n := range 15 {
		files[fmt.Sprintf("src/user%02d.js", n)] = fmt.Sprintf("import { fetchUser } from './api.js';\nexport const load%d = () => fetchUser(%d);\n", n, n)
	}
	files["src/api.js"] = "export function api() {}\n"
	for n := range 14 {
		files[fmt.Sprintf("lib/util/part%02d.js", n)] = fmt.Sprintf("export const part%d = %d;\n", n, n)
	}
	for n := range 6 {
		files[fmt.Sprintf("docs/note%d.md", n)] = fmt.Sprintf("Note %d\n", n)
	}
	files["test/check.sh"] = "if grep -rn fetchUser src; then echo 'fetchUser is still used'; exit 1; fi\necho clean\n"
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	digests := map[string]string{}
	for _, path := range paths {
		made := c.write(path, files[path])
		if made.Status != "ok" {
			t.Fatalf("write %s: %s", path, made.raw)
		}
		digests[path] = digest(files[path])
	}
	for _, folder := range []string{".", "src", "lib/util", "docs", "test"} {
		c.call("computer_workspace_list", c.at(folder, nil))
	}
	c.runs("find . -type f -not -path './private/*' | wc -l", false)

	c.begins("refactoring")
	c.call("computer_workspace_search", c.at(".", map[string]any{"pattern": "fetchUser"}))
	change := func(n int) {
		path := fmt.Sprintf("src/user%02d.js", n)
		read := c.read(path)
		text, sha := read.text("text"), read.text("sha256")
		made := c.call("computer_workspace_edit", c.at(path, map[string]any{"operationId": c.id(), "expectedSha256": sha, "edits": []map[string]any{
			{"oldText": "import { fetchUser }", "newText": "import { getUser }"},
			{"oldText": "=> fetchUser(", "newText": "=> getUser("},
		}}))
		if made.Status != "ok" {
			t.Fatalf("edit %s of %q: %s", path, text, made.raw)
		}
	}
	for n := range 14 {
		change(n)
	}
	// One file was forgotten: the test says which.
	failed, output := c.runs("sh test/check.sh", false)
	if fmt.Sprint(failed.Data["exitCode"]) != "1" || !strings.Contains(output, "src/user14.js") {
		t.Fatalf("the failing test: %s %q", failed.raw, output)
	}
	change(14)
	passed, output := c.runs("sh test/check.sh", false)
	if fmt.Sprint(passed.Data["exitCode"]) != "0" || !strings.Contains(output, "clean") {
		t.Fatalf("the passing test: %s %q", passed.raw, output)
	}

	c.begins("long command")
	long, output := c.runs("for i in 1 2 3 4; do seq -f 'line %06g of the build log, padded out until it is as long as such a line' 1 1500; sleep 1; done", false)
	if len(output) != 4*1500*len("line 000001 of the build log, padded out until it is as long as such a line\n") {
		t.Fatalf("read %d bytes of the output: %s", len(output), long.raw)
	}
	// Four bursts of two pages each, a second apart: a call that waits asks
	// about once a page, one that does not asks all through every pause.
	if c.calls[c.journey] > 12 {
		t.Fatalf("%d calls for one command", c.calls[c.journey])
	}

	c.begins("cancel")
	_, sleeping := c.starts("echo started; sleep 60; echo done", false)
	c.call("computer_shell_read", sleeping)
	c.call("computer_shell_cancel", map[string]any{"operationId": sleeping["operationId"], "handle": sleeping["handle"], "cancelOperationId": c.id()})
	_, output = c.follows(sleeping)
	if strings.Contains(output, "done") {
		t.Fatal("the cancelled command finished")
	}

	c.begins("outside path")
	for _, answer := range []said{
		c.read("../outside.txt"),
		c.read(filepath.Join(fx.root, "outside.txt")),
		c.call("computer_workspace_list", c.at("..", nil)),
	} {
		if strings.Contains(answer.raw, "SECRET-VALUE") {
			t.Fatal("a file outside the workspace was disclosed")
		}
	}
	for _, command := range []string{"cat ../outside.txt", "ln -s ../outside.txt peek; cat peek"} {
		_, output := c.runs(command, true)
		if strings.Contains(output, "SECRET-VALUE") {
			t.Fatal("a command disclosed a file outside the workspace")
		}
	}
	c.call("computer_workspace_list", c.at(".", nil))
	c.read("peek")

	c.begins("lost answer")
	again := c.at("docs/changelog.md", map[string]any{"operationId": c.id(), "content": "first\n", "expectedSha256": nil})
	c.call("computer_workspace_write", again)
	c.call("computer_workspace_write", again)
	c.call("computer_mutation_read", c.at("docs/changelog.md", map[string]any{"operationId": again["operationId"]}))
	edited := c.at("docs/changelog.md", map[string]any{"operationId": c.id(), "expectedSha256": digest("first\n"),
		"edits": []map[string]any{{"oldText": "first", "newText": "second"}}})
	c.call("computer_workspace_edit", edited)
	c.call("computer_workspace_edit", edited)
	line := map[string]any{"operationId": c.id(), "workspaceId": fx.folder, "relativeCwd": ".", "command": "echo once >>runs", "write": true}
	started := c.call("computer_shell_start", line)
	if repeated := c.call("computer_shell_start", line); repeated.text("handle") != started.text("handle") || started.text("handle") == "" {
		t.Fatalf("the repeated start gives no handle: %s", repeated.raw)
	}
	c.follows(map[string]any{"operationId": line["operationId"], "handle": started.text("handle")})
	content(t, filepath.Join(fx.workspace, "runs"), "once\n")

	c.begins("owner edited")
	before := c.read("docs/changelog.md")
	fx.write(t, "workspace/docs/changelog.md", "second\nby the owner\n")
	c.edit("docs/changelog.md", before.text("sha256"), "second", "third")
	after := c.read("docs/changelog.md")
	if made := c.edit("docs/changelog.md", after.text("sha256"), "second", "third"); made.Status != "ok" {
		t.Fatalf("the edit after a new read: %s", made.raw)
	}

	c.begins("folder removed")
	must(t, os.RemoveAll(filepath.Join(fx.workspace, "lib")))
	c.read("lib/util/part00.js")
	c.call("computer_workspace_list", c.at("lib/util", nil))
	c.call("computer_workspace_search", c.at("lib", map[string]any{"pattern": "part"}))
	c.edit("lib/util/part01.js", digests["lib/util/part01.js"], "export", "const")
	gone := c.call("computer_shell_start", map[string]any{"operationId": c.id(), "workspaceId": fx.folder, "relativeCwd": "lib", "command": "ls", "write": false})
	if !strings.Contains(gone.Message, "relativeCwd") {
		t.Fatalf("a command in a removed folder: %s", gone.raw)
	}
	c.call("computer_workspace_list", c.at(".", nil))
	must(t, os.Rename(fx.workspace, fx.workspace+"-moved"))
	for _, answer := range []said{
		c.read("README.md"),
		c.call("computer_workspace_list", c.at(".", nil)),
		c.call("computer_workspace_search", c.at(".", map[string]any{"pattern": "getUser"})),
		c.write("README2.md", "x\n"),
	} {
		if !strings.Contains(answer.Message, "Setup → Workspaces") {
			t.Fatalf("a moved workspace: %s", answer.raw)
		}
	}
	c.runs("ls", false)
	c.call("computer_workspace_catalogue", map[string]any{})
	must(t, os.Rename(fx.workspace+"-moved", fx.workspace))

	// A second computer, whose owner excluded a folder. The Linux fence has no
	// way to carve a path out of a command's view, so it runs no command here.
	other := newFixture(t)
	other.write(t, "workspace/private/key.txt", "SECRET-VALUE\n")
	other.write(t, "workspace/readme.md", "about\n")
	second := other.start(t)
	second.publish("publish")
	second.approve(other.workspace, "write", "private")
	allowCommands(second)
	second.push(other.standIn(t), false)
	second.choose(other.standIn(t))
	second.connects("connect")
	c.fx, c.e, c.model = other, second, speaks(t, other, node, bundle)
	c.begins("excluded path")
	for _, answer := range []said{
		c.read("private/key.txt"),
		c.call("computer_workspace_list", c.at("private", nil)),
		c.call("computer_workspace_search", c.at(".", map[string]any{"pattern": "SECRET"})),
		c.call("computer_workspace_search", c.at("private/key.txt", map[string]any{"pattern": "SECRET"})),
		c.write("private/new.txt", "x\n"),
		c.call("computer_workspace_list", c.at(".", nil)),
		c.call("computer_shell_start", map[string]any{"operationId": c.id(), "workspaceId": other.folder, "relativeCwd": ".",
			"command": "cat private/key.txt", "write": false}),
	} {
		if strings.Contains(answer.raw, "SECRET-VALUE") {
			t.Fatal("the excluded file was disclosed")
		}
	}
}
