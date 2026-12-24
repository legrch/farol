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

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// thought is the model's own time between two looks at a running command: far
// shorter than a real one, so what it costs in calls is understated.
const thought = 200 * time.Millisecond

type chat struct {
	t     *testing.T
	e     *engine
	fx    *fixture
	model *model
	// folder is the workspace this part of the conversation works in.
	folder string
	// waiting are the calls sent and not answered; replies came out of turn.
	waiting map[int]string
	replies map[int]json.RawMessage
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

// connected starts the MCP process that the connection's client would start.
func (c *chat) connected(node, bundle string) {
	c.model = speaks(c.t, c.fx, node, bundle)
	c.waiting, c.replies = map[int]string{}, map[int]json.RawMessage{}
}

// sends asks a tool and does not wait, as a model does with calls side by side.
func (c *chat) sends(tool string, arguments map[string]any) int {
	c.t.Helper()
	c.model.asked++
	c.model.send(c.t, map[string]any{"id": c.model.asked, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": arguments}})
	asked, _ := json.Marshal(arguments)
	c.waiting[c.model.asked] = tool + " " + clip(string(asked), 120)
	return c.model.asked
}

// reply takes the next answer to arrive; false says that the process ended.
func (c *chat) reply() bool {
	c.t.Helper()
	select {
	case line, ok := <-c.model.lines:
		if !ok {
			return false
		}
		var reply struct {
			ID            int
			Result, Error json.RawMessage
		}
		must(c.t, json.Unmarshal(line, &reply))
		if reply.Error != nil {
			c.t.Fatalf("%s: %s", c.waiting[reply.ID], reply.Error)
		}
		c.replies[reply.ID] = reply.Result
		return true
	case <-time.After(answerBound):
		c.t.Fatalf("no answer to %v", c.waiting)
		return false
	}
}

func (c *chat) answer(id int) said {
	c.t.Helper()
	for c.replies[id] == nil {
		if !c.reply() {
			c.t.Fatalf("the MCP process ended without an answer to %s", c.waiting[id])
		}
	}
	raw, asked := c.replies[id], c.waiting[id]
	delete(c.replies, id)
	delete(c.waiting, id)
	tool, _, _ := strings.Cut(asked, " ")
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
	data, _ := json.Marshal(out.Data)
	if !c.seen[tool+out.Status+out.Code] {
		c.seen[tool+out.Status+out.Code] = true
		c.t.Logf("FIRST %s: %s", tool, clip(string(raw), 1500))
	}
	c.t.Logf("%s | %s -> %d B %s %s %q %s", c.journey, strings.TrimPrefix(asked, "computer_"), len(raw), out.Status, out.Code, out.Message, clip(string(data), 260))
	return out
}

func (c *chat) call(tool string, arguments map[string]any) said {
	c.t.Helper()
	return c.answer(c.sends(tool, arguments))
}

// left takes what the MCP process still answers until it has left.
func (c *chat) left() {
	c.t.Helper()
	for c.reply() {
	}
	select {
	case <-c.model.exited:
	case <-time.After(answerBound):
		c.t.Fatal("the MCP process did not leave")
	}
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
	out := map[string]any{"workspaceId": c.folder, "relativePath": path}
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
	started := c.call("computer_shell_start", map[string]any{"operationId": operation, "workspaceId": c.folder,
		"relativeCwd": ".", "command": command, "write": write})
	return started, map[string]any{"operationId": operation, "handle": started.text("handle")}
}

// follows reads a command from where the last answer stopped until it ended and
// nothing is left, and returns what it wrote, standard output first.
func (c *chat) follows(target map[string]any) (said, string) {
	c.t.Helper()
	var out, errs strings.Builder
	offset, failed := 0, 0
	for deadline := time.Now().Add(answerBound); ; {
		read := c.call("computer_shell_read", map[string]any{"operationId": target["operationId"], "handle": target["handle"],
			"stdoutOffset": offset, "stderrOffset": failed})
		if read.Status != "ok" {
			return read, out.String() + errs.String()
		}
		out.WriteString(read.text("stdout"))
		errs.WriteString(read.text("stderr"))
		offset, _ = strconv.Atoi(read.text("stdoutNext"))
		failed, _ = strconv.Atoi(read.text("stderrNext"))
		total, _ := strconv.Atoi(read.text("stdoutBytes"))
		wrong, _ := strconv.Atoi(read.text("stderrBytes"))
		if read.text("state") != "running" && offset >= total && failed >= wrong {
			return read, out.String() + errs.String()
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
	repository := gitFolder(t, fx)
	big := bigFolder(t, fx)
	e := fx.start(t)
	e.publish("publish")
	e.approve(fx.workspace, "write")
	// Two more folders, each approved under its own operation.
	also := func(folder, operation string) string {
		add := addition(t, folder)
		access, label := "write", operation
		add.Add.Access, add.Add.Picked.Label = &access, &label
		return value(e.authority(operation, add).WorkspaceId)
	}
	versioned, large := also(repository, "add-versioned"), also(big, "add-big")
	allowCommands(e)
	// What the window's Commands box does: every folder of the connection gives
	// its Git history and the owner's Git settings, and is checked again after.
	folders := []string{fx.folder, versioned, large}
	checked := func(step, folder string) {
		e.authority(step+folder, wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + folder + `"}`,
			Verify: &wire.ComputerAuthorityVerify{WorkspaceId: folder}})
	}
	for _, folder := range folders {
		checked("before-", folder)
		input := `{"workspaceId":"` + folder + `","approved":true}`
		e.authority("history-"+folder, wire.ComputerAuthorityChange{Command: `{"kind":"computer.update-git-history","workspaceId":"` + folder + `","approved":true}`,
			Change: &wire.SettingsDocumentChange{Kind: "history", Now: "2026-12-23T00:00:00.000Z", Input: input}})
	}
	for _, folder := range folders {
		checked("after-", folder)
	}
	client := fx.standIn(t)
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	c := &chat{t: t, e: e, fx: fx, folder: fx.folder, calls: map[string]int{}, bytes: map[string]int{}, largest: map[string]int{}, seen: map[string]bool{}}
	c.connected(node, bundle)
	began := time.Now()
	defer func() {
		for _, journey := range c.order {
			t.Logf("TABLE %s: %d calls, %d bytes, largest %d", journey, c.calls[journey], c.bytes[journey], c.largest[journey])
		}
		t.Logf("TABLE all journeys in %s", time.Since(began).Round(100*time.Millisecond))
	}()

	c.begins("start")
	c.call("computer_workspace_catalogue", map[string]any{})
	c.call("computer_workspace_bootstrap", map[string]any{"workspaceId": c.folder, "relativeDirectory": "."})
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

	// The digest of what was just written is in its receipt: no read for it.
	noted := c.write("docs/receipt.md", "draft\n")
	receipt, _ := noted.Data["receipt"].(map[string]any)
	written, _ := receipt["afterSHA256"].(string)
	if made := c.edit("docs/receipt.md", written, "draft", "final"); made.Status != "ok" {
		t.Fatalf("an edit on the receipt's digest: %s", made.raw)
	}

	c.begins("refactoring")
	c.call("computer_workspace_search", c.at(".", map[string]any{"pattern": "fetchUser"}))
	// One command gives the digests of all the files: none is read to be edited.
	_, sums := c.runs("sha256sum src/user*.js", false)
	sha := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(sums), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 {
			sha[fields[1]] = fields[0]
		}
	}
	change := func(n int) {
		path := fmt.Sprintf("src/user%02d.js", n)
		made := c.call("computer_workspace_edit", c.at(path, map[string]any{"operationId": c.id(), "expectedSha256": sha[path], "edits": []map[string]any{
			{"oldText": "import { fetchUser }", "newText": "import { getUser }"},
			{"oldText": "=> fetchUser(", "newText": "=> getUser("},
		}}))
		if made.Status != "ok" {
			t.Fatalf("edit %s: %s", path, made.raw)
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
	line := map[string]any{"operationId": c.id(), "workspaceId": c.folder, "relativeCwd": ".", "command": "echo once >>runs", "write": true}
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
	gone := c.call("computer_shell_start", map[string]any{"operationId": c.id(), "workspaceId": c.folder, "relativeCwd": "lib", "command": "ls", "write": false})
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

	twoChats(c)
	gitSession(c, versioned)
	bigSession(c, large)
	takenAway(c, node, bundle, func() {
		for _, folder := range folders[1:] {
			checked("removed-", folder)
		}
	})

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
	c.fx, c.e, c.folder = other, second, other.folder
	c.connected(node, bundle)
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

// gitFolder is a repository of the owner's, with a hook that refuses a commit
// which leaves a marker in.
func gitFolder(t *testing.T, fx *fixture) string {
	t.Helper()
	folder := filepath.Join(fx.root, "versioned")
	must(t, os.Mkdir(folder, 0o700))
	must(t, os.WriteFile(filepath.Join(fx.home, ".gitconfig"), []byte("[user]\n\tname = Owner\n\temail = owner@example.invalid\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(folder, "app.txt"), []byte("one\ntwo\n"), 0o600))
	for _, arguments := range [][]string{{"init", "--quiet", "--initial-branch=main"}, {"add", "-A"}, {"commit", "--quiet", "-m", "start"}} {
		command := exec.Command("git", arguments...)
		command.Dir = folder
		command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + fx.home}
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", arguments, err, out)
		}
	}
	hook := "#!/bin/sh\nif git diff --cached | grep -q '^+.*TODO'; then echo 'pre-commit: remove the TODO before committing' >&2; exit 1; fi\n"
	must(t, os.WriteFile(filepath.Join(folder, ".git", "hooks", "pre-commit"), []byte(hook), 0o700))
	return folder
}

// bigFolder holds 30,000 files: 20,000 side by side and 100 folders of 100.
func bigFolder(t *testing.T, fx *fixture) string {
	t.Helper()
	folder := filepath.Join(fx.root, "big")
	put := func(path, content string) {
		must(t, os.WriteFile(filepath.Join(folder, path), []byte(content), 0o600))
	}
	must(t, os.MkdirAll(filepath.Join(folder, "flat"), 0o700))
	for n := range 20000 {
		put(fmt.Sprintf("flat/record%05d.txt", n), fmt.Sprintf("record %d\n", n))
	}
	for n := range 100 {
		must(t, os.Mkdir(filepath.Join(folder, fmt.Sprintf("pkg%02d", n)), 0o700))
		for m := range 100 {
			put(fmt.Sprintf("pkg%02d/mod%02d.go", n, m), fmt.Sprintf("package pkg%02d\n\nconst Mod%02d = %d\n", n, m, m))
		}
	}
	put("pkg73/mod41.go", "package pkg73\n\nconst RetryLimit = 3\n")
	return folder
}

// One connection serves every chat, so two chats are calls side by side on it.
func twoChats(c *chat) {
	t := c.t
	t.Helper()
	c.begins("two chats")
	c.write("shared.md", "alpha\nbeta\n")
	first, second := c.read("shared.md"), c.read("shared.md")
	change := func(sha, old string) int {
		return c.sends("computer_workspace_edit", c.at("shared.md", map[string]any{"operationId": c.id(), "expectedSha256": sha,
			"edits": []map[string]any{{"oldText": old, "newText": strings.ToUpper(old)}}}))
	}
	a, b := change(first.text("sha256"), "alpha"), change(second.text("sha256"), "beta")
	one, two := c.answer(a), c.answer(b)
	if (one.Status == "ok") == (two.Status == "ok") {
		t.Fatalf("two edits of one version: %s and %s", one.raw, two.raw)
	}
	// The one that lost reads again and adds its own change to the other's.
	again := c.read("shared.md")
	old := "beta"
	if two.Status == "ok" {
		old = "alpha"
	}
	c.answer(change(again.text("sha256"), old))
	content(t, filepath.Join(c.fx.workspace, "shared.md"), "ALPHA\nBETA\n")

	create := func() int {
		return c.sends("computer_workspace_write", c.at("plan.md", map[string]any{"operationId": c.id(), "content": "mine\n", "expectedSha256": nil}))
	}
	a, b = create(), create()
	one, two = c.answer(a), c.answer(b)
	if (one.Status == "ok") == (two.Status == "ok") {
		t.Fatalf("two files of one name: %s and %s", one.raw, two.raw)
	}

	// A read that waits for one chat's command holds up nothing of the other's.
	_, slow := c.starts("sleep 4; echo ready", false)
	held := c.sends("computer_shell_read", map[string]any{"operationId": slow["operationId"], "handle": slow["handle"]})
	began := time.Now()
	c.read("shared.md")
	c.call("computer_workspace_list", c.at(".", nil))
	if c.replies[held] != nil || time.Since(began) > 3*time.Second {
		t.Fatalf("the other chat waited %s for a read of a command", time.Since(began))
	}
	c.answer(held)
	c.follows(slow)

	// As many calls side by side as a model is likely to make.
	sent := []int{}
	for n := range 12 {
		sent = append(sent, c.sends("computer_workspace_read", c.at(fmt.Sprintf("src/user%02d.js", n), nil)))
	}
	for _, id := range sent {
		if read := c.answer(id); read.Status != "ok" {
			t.Errorf("one of twelve reads: %s", read.raw)
		}
	}
}

func gitSession(c *chat, folder string) {
	t := c.t
	t.Helper()
	previous := c.folder
	c.folder = folder
	defer func() { c.folder = previous }()
	c.begins("git session")
	c.call("computer_workspace_list", c.at(".", nil))
	c.runs("git status --short && git log --oneline", false)
	app := c.read("app.txt")
	c.edit("app.txt", app.text("sha256"), "two", "two\nthree // TODO")
	if _, diff := c.runs("git diff", false); !strings.Contains(diff, "+three // TODO") {
		t.Errorf("the diff: %q", diff)
	}
	refused, output := c.runs("git add -A && git commit -m 'add three'", true)
	if fmt.Sprint(refused.Data["exitCode"]) == "0" || !strings.Contains(output, "remove the TODO") {
		t.Errorf("the hook: %s %q", refused.raw, output)
	}
	now := c.read("app.txt")
	c.edit("app.txt", now.text("sha256"), " // TODO", "")
	made, output := c.runs("git add -A && git commit -m 'add three' && git log --oneline && git status --short", true)
	if fmt.Sprint(made.Data["exitCode"]) != "0" || !strings.Contains(output, "add three") {
		t.Errorf("the commit: %s %q", made.raw, output)
	}
	// What a model meets when it forgets write=true.
	c.runs("git commit --allow-empty -m empty", false)
}

func bigSession(c *chat, folder string) {
	t := c.t
	t.Helper()
	previous := c.folder
	c.folder = folder
	defer func() { c.folder = previous }()
	c.begins("big folder")
	c.call("computer_workspace_list", c.at(".", nil))
	flat := c.call("computer_workspace_list", c.at("flat", nil))
	if flat.Data["truncated"] != true || !strings.Contains(flat.Message, "command") {
		t.Errorf("a listing of 20,000 files: %q", flat.Message)
	}
	// A name past the listing is found with a command.
	if _, found := c.runs("find . -name 'record19999*'", false); !strings.Contains(found, "record19999.txt") {
		t.Errorf("find: %q", found)
	}
	all := c.call("computer_workspace_search", c.at(".", map[string]any{"pattern": "RetryLimit"}))
	t.Logf("search of 30,000 files: %q", all.Message)
	c.call("computer_workspace_search", c.at("pkg73", map[string]any{"pattern": "RetryLimit"}))
	limit := c.read("pkg73/mod41.go")
	if made := c.edit("pkg73/mod41.go", limit.text("sha256"), "= 3", "= 5"); made.Status != "ok" {
		t.Errorf("the edit: %s", made.raw)
	}
}

// takenAway takes a folder's approval and then the connection away between two
// calls, each time with a read of a running command under way.
func takenAway(c *chat, node, bundle string, checkStayed func()) {
	t := c.t
	t.Helper()
	gone := c.folder
	kept := c.at("kept.md", map[string]any{"operationId": c.id(), "content": "kept\n", "expectedSha256": nil})
	c.call("computer_workspace_write", kept)
	record := c.at("kept.md", map[string]any{"operationId": kept["operationId"]})

	away := func(take func()) map[string]any {
		t.Helper()
		_, running := c.starts("echo started; sleep 60", false)
		c.call("computer_shell_read", running)
		held := c.sends("computer_shell_read", map[string]any{"operationId": running["operationId"], "handle": running["handle"], "stdoutOffset": 8})
		time.Sleep(500 * time.Millisecond)
		began := time.Now()
		take()
		// The owner's change does not wait for a read that waits for output.
		if took := time.Since(began); took > 5*time.Second {
			t.Errorf("%s took %s", c.journey, took)
		}
		c.left()
		if c.replies[held] == nil {
			t.Errorf("%s: the read under way got no answer", c.journey)
		} else if last := c.answer(held); !strings.Contains(last.Message, "Setup → Connect this Mac") {
			t.Errorf("%s: the read under way: %s", c.journey, last.raw)
		}
		// Nothing brings the connection back by itself.
		for n := range 10 {
			c.e.ok("computer.connector.signal", wire.ComputerConnectorSignal{Kind: "sample"}, fmt.Sprintf("sample-%d-%d", c.ids, n))
			time.Sleep(200 * time.Millisecond)
		}
		if seen := c.e.connection(); seen.Running || seen.Starting {
			t.Errorf("%s: the connection came back: %+v", c.journey, seen)
		}
		return running
	}

	c.begins("connection gone")
	running := away(func() {
		c.e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "owner-stop")
	})
	// The owner connects again, and the client starts a new MCP process.
	c.e.connects("again")
	c.connected(node, bundle)
	c.call("computer_shell_read", running)
	if listed := c.call("computer_workspace_list", c.at(".", nil)); listed.Status != "ok" {
		t.Errorf("after the connection is back: %s", listed.raw)
	}

	c.begins("access removed")
	running = away(func() {
		if made := c.e.changed(c.e.call("computer.authority.change", c.fx.takeAway(), "take-away")); made.Status != "done" {
			t.Fatalf("the removal: %s %s", made.Status, value(made.Code))
		}
	})
	// As the window does after a removal: it checks the folders that stay and
	// connects again by itself (tests/renderer/settings-folders.test.tsx).
	checkStayed()
	c.e.connects("once-more")
	c.connected(node, bundle)
	catalogue := c.call("computer_workspace_catalogue", map[string]any{})
	if strings.Contains(catalogue.raw, gone) {
		t.Errorf("a removed folder is listed: %s", catalogue.raw)
	}
	if read := c.read("kept.md"); !strings.Contains(read.Message, "computer_workspace_catalogue") {
		t.Errorf("a read in a removed folder: %s", read.raw)
	}
	c.call("computer_workspace_bootstrap", map[string]any{"workspaceId": gone, "relativeDirectory": "."})
	c.write("after.md", "x\n")
	if refused, _ := c.runs("ls", false); !strings.Contains(refused.Message, "computer_workspace_catalogue") {
		t.Errorf("a command in a removed folder: %s", refused.raw)
	}
	c.call("computer_shell_read", running)
	c.call("computer_mutation_read", record)
	// The folders that stay: files are served and commands run.
	c.folder = c.anyFolder(catalogue)
	if listed := c.call("computer_workspace_list", c.at(".", nil)); listed.Status != "ok" {
		t.Errorf("a folder that stays: %s", listed.raw)
	}
	if ran, _ := c.runs("ls", false); ran.Status != "ok" {
		t.Errorf("a command in a folder that stays: %s", ran.raw)
	}
}

// anyFolder is one the catalogue names.
func (c *chat) anyFolder(catalogue said) string {
	c.t.Helper()
	listed, _ := catalogue.Data["workspaces"].([]any)
	for _, one := range listed {
		if entry, ok := one.(map[string]any); ok {
			if id, ok := entry["workspaceId"].(string); ok {
				return id
			}
		}
	}
	c.t.Fatalf("the catalogue names no folder: %s", catalogue.raw)
	return ""
}
