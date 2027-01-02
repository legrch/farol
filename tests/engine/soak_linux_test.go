//go:build linux

package engine

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// TestWhatALongRunLeavesBehind is a measurement, not a check: it runs only where
// a number of operations is named. The engine lives for all of them, the
// Computer MCP process of the same binary asks them as ChatGPT would, and the
// connector is stopped and started between.
//
//	go test ./tests/engine -run LongRun -v -timeout=18m -args -soak=20000
var (
	soakOperations = flag.Int("soak", 0, "measure what this many operations leave behind")
	soakSession    = flag.Int("soak-session", 100, "operations of one connector session")
)

// soakProbe is added to the engine's build by an overlay, for this run alone: on
// SIGUSR2 it writes what only the process itself can tell, of the engine and of
// its computer-mcp command alike. It is in no product
// binary, nor is the other change of that overlay.
const soakProbe = `package main

import (
	"encoding/json"
	"os"
	"os/signal"
	"runtime"
	"runtime/pprof"
	"strconv"
	"syscall"
)

func init() {
	directory := os.Getenv("FAROL_SOAK_PROBE")
	if directory == "" {
		return
	}
	runtime.MemProfileRate = 32 * 1024
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGUSR2)
	go func() {
		for n := 1; ; n++ {
			<-asked
			runtime.GC()
			runtime.GC()
			var memory runtime.MemStats
			runtime.ReadMemStats(&memory)
			base := directory + "/engine-" + strconv.Itoa(n)
			if len(os.Args) > 1 && os.Args[1] == "computer-mcp" {
				base = directory + "/mcp-" + strconv.Itoa(os.Getpid())
			}
			for suffix, profile := range map[string]struct {
				name  string
				debug int
			}{".heap": {"heap", 0}, ".goroutines": {"goroutine", 1}} {
				if file, err := os.Create(base + suffix); err == nil {
					_ = pprof.Lookup(profile.name).WriteTo(file, profile.debug)
					_ = file.Close()
				}
			}
			raw, _ := json.Marshal(map[string]uint64{"heap": memory.HeapAlloc, "objects": memory.HeapObjects,
				"stacks": memory.StackInuse, "goroutines": uint64(runtime.NumGoroutine())})
			_ = os.WriteFile(base+".tmp", raw, 0600)
			_ = os.Rename(base+".tmp", base+".json")
		}
	}()
}
`

// probes is where both processes write what they are asked about.
var probes string

func init() {
	prepared = func(directory string) error {
		if *soakOperations == 0 {
			return nil
		}
		probes = filepath.Join(directory, "probes")
		source := filepath.Join(directory, "probe.go")
		main, err := filepath.Abs(filepath.Join("..", "..", "apps", "engine", "cmd", "farol", "zz_soak_probe.go"))
		if err != nil {
			return err
		}
		// The core admits 32 connector sessions in ten minutes: the 200 of this
		// run take far less, so the measured binary alone admits them all.
		limited, err := filepath.Abs(filepath.Join("..", "..", "apps", "engine", "modules", "computer", "app", "services", "session", "service.go"))
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(limited)
		if err != nil {
			return err
		}
		raised := strings.Replace(string(raw), "openBurst  = 32", "openBurst  = 1 << 20", 1)
		if raised == string(raw) {
			return errors.New("the bound of connector sessions is not where this run expects it")
		}
		unlimited := filepath.Join(directory, "service.go")
		listed := filepath.Join(directory, "overlay.json")
		overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{main: source, limited: unlimited}})
		if err != nil {
			return err
		}
		engineFlags = append(engineFlags, "-overlay="+listed)
		engineEnvironment = append(engineEnvironment, "FAROL_SOAK_PROBE="+probes)
		return errors.Join(os.Mkdir(probes, 0700), os.WriteFile(source, []byte(soakProbe), 0600),
			os.WriteFile(unlimited, []byte(raised), 0600), os.WriteFile(listed, overlay, 0600))
	}
}

// model is the MCP process of one connector session, spoken to over its stdio.
type model struct {
	command *exec.Cmd
	input   io.WriteCloser
	lines   chan []byte
	exited  chan struct{}
	asked   int
}

// speaks starts the MCP process on the launch file the newest client was given,
// and greets it as an MCP client does.
func speaks(t *testing.T, fx *fixture) *model {
	t.Helper()
	contracts := fx.contracts(t)
	return greets(t, fx, "--launch-contract", contracts[len(contracts)-1])
}

// greets starts the MCP process with these arguments and greets it.
func greets(t *testing.T, fx *fixture, arguments ...string) *model {
	t.Helper()
	m := &model{
		lines:  make(chan []byte, 16),
		exited: make(chan struct{}),
	}
	m.command = exec.Command(binary, append([]string{"computer-mcp"}, arguments...)...)
	m.command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + fx.home, "FAROL_SOAK_PROBE=" + probes}
	m.command.Stderr = os.Stderr
	var err error
	m.input, err = m.command.StdinPipe()
	must(t, err)
	output, err := m.command.StdoutPipe()
	must(t, err)
	must(t, m.command.Start())
	go func() {
		reader := bufio.NewReader(output)
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				break
			}
			m.lines <- line
		}
		close(m.lines)
		_ = m.command.Wait()
		close(m.exited)
	}()
	t.Cleanup(func() { _ = m.command.Process.Kill() })
	m.ask(t, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "soak", "version": "1"},
	})
	m.send(t, map[string]any{"method": "notifications/initialized"})
	return m
}

func (m *model) send(t *testing.T, message map[string]any) {
	t.Helper()
	message["jsonrpc"] = "2.0"
	raw, err := json.Marshal(message)
	must(t, err)
	_, err = m.input.Write(append(raw, '\n'))
	must(t, err)
}

func (m *model) ask(t *testing.T, method string, params any) json.RawMessage {
	t.Helper()
	m.asked++
	m.send(t, map[string]any{
		"id":     m.asked,
		"method": method,
		"params": params,
	})
	deadline := time.After(answerBound)
	for {
		select {
		case line, ok := <-m.lines:
			if !ok {
				t.Fatalf("%s: the MCP process ended", method)
			}
			var reply struct {
				ID     int
				Result json.RawMessage
				Error  json.RawMessage
			}
			must(t, json.Unmarshal(line, &reply))
			if reply.ID != m.asked {
				continue
			}
			if reply.Error != nil {
				t.Fatalf("%s: %s", method, reply.Error)
			}
			return reply.Result
		case <-deadline:
			t.Fatalf("%s: no answer", method)
		}
	}
}

// toolAnswer is what a tool said.
type toolAnswer struct {
	Status string
	Code   string
	Data   map[string]any
}

func (a toolAnswer) text(name string) string {
	value, _ := a.Data[name].(string)
	return value
}

// long is the whole run.
type long struct {
	t     *testing.T
	e     *engine
	fx    *fixture
	model *model

	operations int
	starts     int
	sessions   int
	// outcomes counts each tool's answers, and said keeps one of each.
	outcomes map[string]int
	said     map[string]string
	spent    map[string]time.Duration
	sampled  int
	content  [8]string
	revision string
}

func (l *long) tool(name string, arguments map[string]any) toolAnswer {
	l.t.Helper()
	defer l.time(name, time.Now())
	raw := l.model.ask(l.t, "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	})
	var reply struct {
		Structured toolAnswer      `json:"structuredContent"`
		Content    json.RawMessage `json:"content"`
	}
	must(l.t, json.Unmarshal(raw, &reply))
	key := name + " " + reply.Structured.Status + " " + reply.Structured.Code
	if l.outcomes[key]++; l.outcomes[key] == 1 {
		l.said[key] = string(raw[:min(len(raw), 600)])
	}
	return reply.Structured
}

func (l *long) time(what string, from time.Time) { l.spent[what] += time.Since(from) }

func (l *long) id() string {
	l.operations++
	return fmt.Sprintf("00000000-0000-4000-9000-%012d", l.operations)
}

func (l *long) at(relative string, extra map[string]any) map[string]any {
	out := map[string]any{
		"workspaceId":  l.fx.folder,
		"relativePath": relative,
	}
	maps.Copy(out, extra)
	return out
}

// shell runs one command and reads it to its end, as far as its output goes.
func (l *long) shell(line, cwd string, cancel bool) {
	l.t.Helper()
	operation := l.id()
	started := l.tool("computer_shell_start", map[string]any{
		"operationId": operation,
		"workspaceId": l.fx.folder,
		"relativeCwd": cwd,
		"command":     line,
		"write":       true,
	})
	handle := started.text("handle")
	if handle == "" {
		return
	}
	target := map[string]any{
		"operationId": operation,
		"handle":      handle,
	}
	if cancel {
		l.tool("computer_shell_cancel", map[string]any{
			"operationId":       operation,
			"handle":            handle,
			"cancelOperationId": l.id(),
		})
	}
	offset := 0
	for deadline := time.Now().Add(answerBound); ; {
		target["stdoutOffset"] = offset
		read := l.tool("computer_shell_read", target)
		next, _ := strconv.Atoi(read.text("stdoutNext"))
		total, _ := strconv.Atoi(read.text("stdoutBytes"))
		if read.text("state") != "running" && next >= total {
			return
		}
		offset = next
		if time.Now().After(deadline) {
			l.t.Fatalf("%q did not end: %+v", line, read)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// operate is one operation of the mix; n chooses which.
func (l *long) operate(n int) {
	l.t.Helper()
	// A command takes many times what a file call does: they run in every fourth
	// turn of the mix, and reads take their places in the others.
	if kind := n % 16; n/16%4 != 0 && (kind == 6 || kind == 7 || kind == 12 || kind == 14) {
		l.tool("computer_workspace_read", l.at("notes/small.txt", nil))
		return
	}
	file := n / 16 % len(l.content)
	name := fmt.Sprintf("notes/edit-%d.txt", file)
	switch n % 16 {
	case 0:
		l.tool("computer_workspace_list", l.at(".", nil))
	case 1:
		l.tool("computer_workspace_read", l.at("notes/small.txt", nil))
	case 2:
		l.tool("computer_workspace_read", l.at("notes/large.txt", map[string]any{
			"offset": 0,
			"length": 262144,
		}))
	case 3:
		l.tool("computer_workspace_search", l.at(".", map[string]any{"pattern": "needle"}))
	case 4:
		from, to := "draft", "final"
		if strings.Contains(l.content[file], to) {
			from, to = to, from
		}
		made := l.tool("computer_workspace_edit", l.at(name, map[string]any{
			"operationId":    l.id(),
			"expectedSha256": digest(l.content[file]),
			"edits":          []map[string]any{{"oldText": from, "newText": to}},
		}))
		if made.Status == "ok" {
			l.content[file] = strings.Replace(l.content[file], from, to, 1)
		}
	case 5:
		written := "notes/written-" + strconv.Itoa(n)
		operation, content := l.id(), "written "+strconv.Itoa(n)+"\n"
		l.tool("computer_workspace_write", l.at(written, map[string]any{
			"operationId":    operation,
			"content":        content,
			"expectedSha256": nil,
		}))
		l.tool("computer_mutation_read", l.at(written, map[string]any{"operationId": operation}))
		l.tool("computer_workspace_remove", l.at(written, map[string]any{
			"operationId":    l.id(),
			"expectedSha256": digest(content),
		}))
	case 6:
		l.shell("echo done", ".", false)
	case 7:
		l.shell("head -c 200000 /dev/zero | tr '\\0' a", ".", false)
	case 8:
		// A link that leads out of the folder.
		l.tool("computer_workspace_read", l.at("notes/outside", nil))
	case 9:
		l.tool("computer_workspace_edit", l.at(name, map[string]any{
			"operationId":    l.id(),
			"expectedSha256": digest("stale"),
			"edits":          []map[string]any{{"oldText": "draft", "newText": "other"}},
		}))
	case 10:
		l.tool("computer_workspace_catalogue", map[string]any{})
	case 11:
		l.tool("computer_workspace_bootstrap", map[string]any{
			"workspaceId":       l.fx.folder,
			"relativeDirectory": ".",
		})
	case 12:
		l.shell("sleep 30", ".", true)
	case 13:
		l.shell("true", "absent", false)
	case 14:
		l.shell("echo refused >&2; exit 7", ".", false)
	case 15:
		l.tool("computer_workspace_read", l.at("notes/absent.txt", nil))
	}
}

// window is what the desktop asks while its Activity page is open.
func (l *long) window() {
	l.t.Helper()
	defer l.time("window", time.Now())
	var cursor *string
	for {
		request := wire.OperationLogSnapshotRequest{
			Writer: "desktop",
			Cursor: cursor,
		}
		if cursor == nil && l.revision != "" {
			request.Known = &l.revision
		}
		outcome := l.e.call("operation.log.snapshot", request, "")
		if outcome.Status != "ok" {
			l.outcomes["snapshot "+outcome.Status+" "+value(outcome.Code)]++
			return
		}
		page := data[wire.OperationLogSnapshotResponse](l.t, "OperationLogSnapshotResponse", outcome)
		if cursor = page.Next; cursor == nil {
			l.revision = page.Revision
			return
		}
	}
}

// abandoned is a window that asked and went away: nobody takes its answers up,
// and its next page is never asked for.
func (l *long) abandoned() {
	l.t.Helper()
	l.e.start("computer.connector.observe", wire.ComputerConnectorObserve{
		After:          "0",
		DeadlineMillis: deadline(),
	}, "")
	l.e.start("operation.log.snapshot", wire.OperationLogSnapshotRequest{Writer: "desktop"}, "")
	l.revision = ""
}

// restarts is the owner's Stop and Start around the connector's client. Every
// tenth time the MCP process is lost first.
func (l *long) restarts(client tunnel) {
	l.t.Helper()
	l.sessions++
	lost := l.sessions%10 == 0
	if lost {
		must(l.t, l.model.command.Process.Kill())
		<-l.model.exited
	}
	from := time.Now()
	stopped := data[wire.ComputerConnectorStopped](l.t, "ComputerConnectorStopped",
		l.e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "soak-stop-"+strconv.Itoa(l.sessions)))
	l.outcomes["connector.stop "+stopped.Status+" "+value(stopped.Code)]++
	select {
	case <-l.model.exited:
	case <-time.After(answerBound):
		l.t.Fatal("the MCP process stayed after the Stop")
	}
	l.time("stop", from)
	from = time.Now()
	l.e.push(client, false)
	if got := l.e.starts("start", "soak-start-"+strconv.Itoa(l.sessions)); got != "done" {
		raw, _ := os.ReadFile(filepath.Join(l.fx.home, "tunnel-client.log"))
		l.t.Logf("SOAK the client's last words: %s", raw[max(0, len(raw)-3000):])
		seen, _ := json.Marshal(l.e.connection())
		l.t.Logf("SOAK the connector as the window sees it: %s", seen)
		l.t.Fatalf("start %d after a Stop (MCP lost: %t) answered %q after %s", l.sessions, lost, got, time.Since(from))
	}
	l.time("start", from)
	from = time.Now()
	l.model = speaks(l.t, l.fx)
	l.time("mcp", from)
}

// descriptors counts the open files of a process by what they are.
func descriptors(pid int) (int, map[string]int) {
	kinds := map[string]int{}
	found, _ := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	for _, each := range found {
		target, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, each.Name()))
		if err != nil {
			continue
		}
		kinds[counted.ReplaceAllString(target, "*")]++
	}
	return len(found), kinds
}

var counted = regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}|[0-9a-f]{16,}|[0-9]{3,}`)

func resident(pid int) int {
	raw, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	for line := range strings.Lines(string(raw)) {
		if rest, found := strings.CutPrefix(line, "VmRSS:"); found {
			kb, _ := strconv.Atoi(strings.Fields(rest)[0])
			return kb
		}
	}
	return 0
}

// children counts the processes of parent, and those only waiting to be reaped.
func children(parent int) (running, zombies int) {
	found, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range found {
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		state, of, alive := processState(pid)
		if of != parent {
			continue
		}
		if alive {
			running++
		} else if state == "Z" {
			zombies++
		}
	}
	return running, zombies
}

// probed asks a process for its own figures and waits for them.
func probed(t *testing.T, pid int, path string) map[string]uint64 {
	t.Helper()
	must(t, syscall.Kill(pid, syscall.SIGUSR2))
	for end := time.Now().Add(answerBound); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if raw, err := os.ReadFile(path); err == nil {
			var out map[string]uint64
			must(t, json.Unmarshal(raw, &out))
			must(t, os.Remove(path))
			return out
		}
	}
	t.Fatal("no figures from", pid)
	return nil
}

// stored is what each directory of the run holds, identifiers and numbers in
// names read as one.
func stored(fx *fixture) map[string]occupancy {
	out := map[string]occupancy{}
	add := func(root, prefix string) {
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || entry.Name() == "tunnel-client.log" {
				return nil
			}
			relative, _ := filepath.Rel(root, filepath.Dir(path))
			parts := strings.Split(counted.ReplaceAllString(relative, "*"), string(filepath.Separator))
			key := prefix + strings.Join(parts[:min(len(parts), 3)], "/")
			held := out[key]
			held.files++
			if info, err := entry.Info(); err == nil && entry.Type().IsRegular() {
				held.bytes += int(info.Size())
			}
			out[key] = held
			return nil
		})
	}
	add(fx.state, "state/")
	add(fx.home, "home/")
	add(filepath.Join(fx.root, "tmp"), "client-tmp/")
	shared, _ := filepath.Glob("/tmp/farol*")
	for _, path := range shared {
		if strings.HasPrefix(filepath.Base(path), "farol-engine-") {
			continue
		}
		key := "/tmp/" + counted.ReplaceAllString(filepath.Base(path), "*")
		held := out[key]
		held.files++
		out[key] = held
	}
	return out
}

func median(samples []time.Duration) float64 {
	slices.Sort(samples)
	return float64(samples[len(samples)/2].Microseconds()) / 1000
}

// checkpoint writes one line of the table and the folders under it.
func (l *long) checkpoint(done int) {
	t := l.t
	t.Helper()
	var reads, commands []time.Duration
	for range 5 {
		from := time.Now()
		l.tool("computer_workspace_read", l.at("notes/small.txt", nil))
		reads = append(reads, time.Since(from))
		from = time.Now()
		l.shell("true", ".", false)
		commands = append(commands, time.Since(from))
	}
	pid, mcp := l.e.command.Process.Pid, l.model.command.Process.Pid
	var spent []string
	for _, what := range slices.Sorted(maps.Keys(l.spent)) {
		spent = append(spent, fmt.Sprintf("%s %.1fs", strings.TrimPrefix(what, "computer_"), l.spent[what].Seconds()))
	}
	t.Logf("SOAK %d | time so far: %s", done, strings.Join(spent, "; "))
	// The probe numbers its samples by the times it was asked.
	l.sampled++
	own := probed(t, pid, fmt.Sprintf("%s/engine-%d.json", probes, l.sampled))
	theirs := probed(t, mcp, fmt.Sprintf("%s/mcp-%d.json", probes, mcp))
	fds, kinds := descriptors(pid)
	mcpFDs, _ := descriptors(mcp)
	running, zombies := children(pid)
	t.Logf("SOAK %d | engine heap KB %d objects %d stacks KB %d goroutines %d rss KB %d fds %d children %d zombies %d | mcp heap KB %d objects %d stacks KB %d goroutines %d rss KB %d fds %d | read ms %.1f command ms %.1f | sessions %d",
		done, own["heap"]/1024, own["objects"], own["stacks"]/1024, own["goroutines"], resident(pid), fds, running, zombies,
		theirs["heap"]/1024, theirs["objects"], theirs["stacks"]/1024, theirs["goroutines"], resident(mcp), mcpFDs, median(reads), median(commands), l.sessions)
	held := stored(l.fx)
	var line []string
	for _, name := range slices.Sorted(maps.Keys(held)) {
		line = append(line, fmt.Sprintf("%s %d/%d", name, held[name].files, held[name].bytes))
	}
	t.Logf("SOAK %d | folders files/bytes: %s", done, strings.Join(line, "; "))
	if done != 0 && done != *soakOperations {
		return
	}
	var open []string
	for _, kind := range slices.Sorted(maps.Keys(kinds)) {
		open = append(open, fmt.Sprintf("%s %d", kind, kinds[kind]))
	}
	t.Logf("SOAK %d | engine descriptors: %s", done, strings.Join(open, "; "))
}

// listed names what the state folders and the sockets' folders hold at the end.
func listed(t *testing.T, fx *fixture) {
	t.Helper()
	shared, _ := filepath.Glob("/tmp/farol-mcp-*")
	for _, root := range append([]string{fx.state}, shared...) {
		var found []string
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && path != root {
				size := int64(0)
				if info, err := entry.Info(); err == nil && entry.Type().IsRegular() {
					size = info.Size()
				}
				found = append(found, fmt.Sprintf("%s %d", strings.TrimPrefix(path, fx.state), size))
			}
			return nil
		})
		t.Logf("SOAK holds %s: %d entries: %s", root, len(found), strings.Join(found[:min(len(found), 80)], "; "))
	}
}

// profiled writes what the engine's heap gained since its third sample, and its
// goroutines then and last.
func (l *long) profiled() {
	t := l.t
	first, last := min(3, l.sampled), l.sampled
	for _, sample := range []string{"inuse_space", "inuse_objects"} {
		out, err := exec.Command("go", "tool", "pprof", "-top", "-nodecount=30", "-sample_index="+sample,
			"-diff_base="+fmt.Sprintf("%s/engine-%d.heap", probes, first), binary, fmt.Sprintf("%s/engine-%d.heap", probes, last)).CombinedOutput()
		t.Logf("SOAK heap %s from sample %d to %d (%v):\n%s", sample, first, last, err, out)
	}
	for _, n := range []int{first, last} {
		raw, err := os.ReadFile(fmt.Sprintf("%s/engine-%d.goroutines", probes, n))
		must(t, err)
		t.Logf("SOAK goroutines at sample %d:\n%s", n, raw[:min(len(raw), 12_000)])
	}
}

func TestWhatALongRunLeavesBehind(t *testing.T) {
	if *soakOperations == 0 {
		t.Skip("a measurement: name a number with -args -soak=20000")
	}
	if *soakOperations < 0 || *soakSession <= 0 {
		t.Fatal("-soak and -soak-session are numbers of operations above zero")
	}
	fx := newFixture(t)
	l := &long{
		t:        t,
		fx:       fx,
		outcomes: map[string]int{},
		said:     map[string]string{},
		spent:    map[string]time.Duration{},
	}
	fx.write(t, "workspace/notes/small.txt", "a needle in a small file\n")
	fx.write(t, "workspace/notes/large.txt", strings.Repeat("a line of a large file\n", 20_000))
	for n := range l.content {
		l.content[n] = "status = draft\n"
		fx.write(t, fmt.Sprintf("workspace/notes/edit-%d.txt", n), l.content[n])
	}
	must(t, os.Symlink("/etc/hostname", filepath.Join(fx.workspace, "notes", "outside")))
	l.e = fx.start(t)
	l.e.publish("publish")
	l.e.approve(fx.workspace, "write")
	allowCommands(l.e)
	l.e.ok("operation.log.labels", wire.OperationLogLabelsRequest{
		Workspaces: &[]wire.OperationLogWorkspace{{Id: fx.folder, Label: "Project"}}}, "")
	client := fx.standIn(t)
	l.e.push(client, false)
	l.e.choose(client)
	l.e.connects("connect")
	l.model = speaks(t, fx)

	// Also of a run that failed: what was held when it did is the question.
	defer l.profiled()
	every := max(*soakOperations/20, 1)
	began := time.Now()
	for n := range *soakOperations {
		if n%every == 0 {
			l.checkpoint(n)
		}
		if n > 0 && n%*soakSession == 0 {
			l.restarts(client)
		}
		l.operate(n)
		// The Activity page is open for every other checkpoint's operations.
		if (n/every)%2 == 0 && n%40 == 0 {
			l.window()
		}
		if n%500 == 250 {
			l.abandoned()
		}
	}
	l.checkpoint(*soakOperations)
	listed(t, fx)
	t.Logf("SOAK %d operations and %d sessions in %s", *soakOperations, l.sessions, time.Since(began).Round(time.Second))
	for _, key := range slices.Sorted(maps.Keys(l.outcomes)) {
		t.Logf("SOAK outcome %d x %s: %s", l.outcomes[key], key, l.said[key])
	}

	l.e.kill(t)
	t.Logf("SOAK the engine's standard error: %d bytes: %s", l.e.stderr.Len(), l.e.stderr.Bytes()[:min(l.e.stderr.Len(), 4_000)])
}
