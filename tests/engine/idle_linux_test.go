//go:build linux

package engine

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// TestWhatTheEngineCostsWhileNobodyUsesIt is a measurement, not a check: it
// runs only where a window is named, and writes what the engine did in it.
//
//	go test ./tests/engine -run Costs -v -timeout=15m -args -idle=60s
//
// The desktop's side of the link is a model of the desktop's own rates: the
// waiting read of the connector's state, the log's snapshot every 1.5 s while
// the window shows, a check of the connector every 30 s and, where a connector
// runs, the MCP process's waiting read for a Stop. Each window is measured
// twice, the second time under strace, which slows what it watches.
var idle = flag.Duration("idle", 0, "measure what the engine costs while nobody uses it, over this window")

// idleEntries fills the log as some weeks of use would.
const idleEntries = 5000

func TestWhatTheEngineCostsWhileNobodyUsesIt(t *testing.T) {
	if *idle == 0 {
		t.Skip("a measurement: name a window with -args -idle=60s")
	}
	fx := newFixture(t)
	e := fx.start(t)
	e.publish("publish")
	e.approve(fx.workspace, "write")
	filled(e, idleEntries)

	desk := &desktopModel{
		e:     e,
		shown: true,
	}
	e.send = counting{e.send, &desk.sent}
	measured(t, "disconnected, window shown", desk)
	desk.shown = false
	measured(t, "disconnected, window hidden", desk)

	allowCommands(e)
	desk.member = e.connect()
	desk.member.discover()
	desk.member.send = counting{desk.member.send, &desk.sent}
	desk.shown = true
	measured(t, "connected and idle, window shown", desk)
	desk.shown = false
	measured(t, "connected and idle, window hidden", desk)

	started := desk.member.command("long", "sleep 900")
	if started.Status != "ok" {
		t.Logf("IDLE one long command: NOT MEASURED, %s %s", started.Status, value(started.Code))
	} else {
		desk.shown = true
		measured(t, "one long command, window shown", desk)
		desk.shown = false
		measured(t, "one long command, window hidden", desk)
	}
	e.kill(t)
	t.Logf("IDLE the engine's standard error over the whole run: %d bytes: %s", e.stderr.Len(), e.stderr)
}

func filled(e *engine, entries int) {
	e.t.Helper()
	for sent := 0; sent < entries; {
		var batch []wire.OperationLogItem
		for ; len(batch) < 64 && sent < entries; sent++ {
			batch = append(batch, wire.OperationLogItem{Event: json.RawMessage(fmt.Sprintf(
				`{"at":%d,"source":"You","kind":"general.update","target":{},"durationMs":1,"stated":{"outcome":"done","code":null}}`,
				time.Now().UnixMilli()))})
		}
		e.ok("operation.log.append", wire.OperationLogAppendRequest{
			Writer:  "desktop",
			Entries: batch,
		}, "")
	}
}

// desktopModel is what the desktop and the MCP process ask while nobody does
// anything. It keeps its waiting reads across windows, as they do.
type desktopModel struct {
	e      *engine
	member *connector
	shown  bool

	after    string
	revision string
	watching string
	stopping string
	reading  string
	requests int
	sent     int
	taken    int
}

type counting struct {
	w io.Writer
	n *int
}

func (c counting) Write(p []byte) (int, error) {
	*c.n += len(p)
	return c.w.Write(p)
}

func (d *desktopModel) asked(p *peer, method string, body any) string {
	d.requests++
	return p.start(method, body, "")
}

func (d *desktopModel) watch() {
	if d.after == "" {
		d.after = "0"
	}
	d.watching = d.asked(d.e.peer, "computer.connector.observe", wire.ComputerConnectorObserve{After: d.after,
		DeadlineMillis: strconv.FormatInt(time.Now().Add(14*time.Second).UnixMilli(), 10)})
}

func (d *desktopModel) snapshot(cursor *string) {
	request := wire.OperationLogSnapshotRequest{
		Writer: "desktop",
		Cursor: cursor,
	}
	if cursor == nil && d.revision != "" {
		request.Known = &d.revision
	}
	d.reading = d.asked(d.e.peer, "operation.log.snapshot", request)
}

// run drives the link for the window.
func (d *desktopModel) run(t *testing.T, window time.Duration) {
	t.Helper()
	end := time.After(window)
	look := time.NewTicker(1500 * time.Millisecond)
	defer look.Stop()
	sample := time.NewTicker(30 * time.Second)
	defer sample.Stop()
	var again <-chan time.Time
	if d.watching == "" {
		d.watch()
	}
	var member <-chan wire.Response
	if d.member != nil {
		member = d.member.responses
		if d.stopping == "" {
			d.stopping = d.asked(d.member.peer, "computer.member.observe", wire.Empty{})
		}
	}
	for {
		select {
		case <-end:
			return
		case <-again:
			again = nil
			d.watch()
		case <-look.C:
			if d.shown && d.reading == "" {
				d.snapshot(nil)
			}
		case <-sample.C:
			d.requests++
			d.e.start("computer.connector.signal", wire.ComputerConnectorSignal{Kind: "sample"}, "sample-"+strconv.Itoa(d.requests))
		case response, ok := <-d.e.responses:
			if !ok || response.Id == nil || response.Result == nil {
				t.Fatalf("the engine link: %+v", response.Error)
			}
			raw, err := json.Marshal(response)
			must(t, err)
			d.taken += len(raw) + 4
			switch *response.Id {
			case d.watching:
				var seen struct {
					Sequence string
				}
				must(t, json.Unmarshal(response.Result.Data, &seen))
				if seen.Sequence != "" && seen.Sequence != d.after {
					d.after = seen.Sequence
					d.watch()
				} else {
					again = time.After(time.Second)
					d.watching = ""
				}
			case d.reading:
				var page struct {
					Revision string
					Next     *string
				}
				must(t, json.Unmarshal(response.Result.Data, &page))
				d.reading = ""
				if page.Next != nil {
					d.snapshot(page.Next)
				} else {
					d.revision = page.Revision
				}
			}
		case response, ok := <-member:
			if !ok || response.Id == nil {
				t.Fatal("the connector link ended")
			}
			if *response.Id == d.stopping {
				d.stopping = d.asked(d.member.peer, "computer.member.observe", wire.Empty{})
			}
		}
	}
}

// measured drives one window twice and writes what the engine did, per hour.
func measured(t *testing.T, state string, d *desktopModel) {
	t.Helper()
	pid := d.e.command.Process.Pid
	hour := func(n int) int { return int(float64(n) * float64(time.Hour) / float64(*idle)) }
	// The first window after a change of state is not this state's.
	d.run(t, 3*time.Second)

	// The harness's own walks of the directories stay outside the watched window.
	sizes := occupied(t, d.e.fx.root)
	watched := watch(t, d.e.fx.root)
	before := process(t, pid)
	d.requests, d.sent, d.taken = 0, 0, 0
	d.run(t, *idle)
	after := process(t, pid)
	events := watched()
	later := occupied(t, d.e.fx.root)

	t.Logf("IDLE %s | per hour: requests %d, link bytes to engine %d, from engine %d", state, hour(d.requests), hour(d.sent), hour(d.taken))
	t.Logf("IDLE %s | per hour: cpu ms %d, wakeups %d, read calls %d, write calls %d, bytes read %d, bytes written %d, bytes to disk %d",
		state, hour(after.cpu-before.cpu), hour(after.switches-before.switches), hour(after.io["syscr"]-before.io["syscr"]),
		hour(after.io["syscw"]-before.io["syscw"]), hour(after.io["rchar"]-before.io["rchar"]), hour(after.io["wchar"]-before.io["wchar"]),
		hour(after.io["write_bytes"]-before.io["write_bytes"]))
	t.Logf("IDLE %s | growth per hour: files %d, bytes %d", state, hour(later.files-sizes.files), hour(later.bytes-sizes.bytes))
	for _, name := range slices.Sorted(maps.Keys(events)) {
		t.Logf("IDLE %s | file event per hour: %d %s", state, hour(events[name]), name)
	}
	traced(t, state, d, pid)
}

type usage struct {
	cpu      int
	switches int
	io       map[string]int
}

func process(t *testing.T, pid int) usage {
	t.Helper()
	out := usage{io: map[string]int{}}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	must(t, err)
	_, after, _ := strings.Cut(string(raw), ") ")
	fields := strings.Fields(after)
	for _, field := range fields[11:13] {
		ticks, err := strconv.Atoi(field)
		must(t, err)
		out.cpu += ticks * 10
	}
	counters, err := os.ReadFile(fmt.Sprintf("/proc/%d/io", pid))
	must(t, err)
	for _, line := range strings.Split(string(counters), "\n") {
		if name, value, found := strings.Cut(line, ": "); found {
			out.io[name], _ = strconv.Atoi(value)
		}
	}
	tasks, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/status", pid))
	must(t, err)
	for _, task := range tasks {
		status, err := os.ReadFile(task)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(status), "\n") {
			if name, value, found := strings.Cut(line, ":"); found && strings.HasSuffix(name, "ctxt_switches") {
				count, _ := strconv.Atoi(strings.TrimSpace(value))
				out.switches += count
			}
		}
	}
	return out
}

type occupancy struct {
	files int
	bytes int
}

func occupied(t *testing.T, root string) occupancy {
	t.Helper()
	var out occupancy
	for _, directory := range []string{"state", "home"} {
		_ = filepath.WalkDir(filepath.Join(root, directory), func(path string, entry os.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() || entry.Name() == "tunnel-client.log" {
				return nil
			}
			if info, err := entry.Info(); err == nil {
				out.files++
				out.bytes += int(info.Size())
			}
			return nil
		})
	}
	return out
}

var drawn = regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}|[0-9a-f]{32,}|[0-9]{6,}`)

// watch counts what is opened and changed below root until the answered call.
func watch(t *testing.T, root string) func() map[string]int {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	must(t, err)
	queue := os.NewFile(uintptr(fd), "inotify")
	var found []string
	for _, below := range []string{"state", "home", "workspace"} {
		_ = filepath.WalkDir(filepath.Join(root, below), func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				found = append(found, path)
			}
			return nil
		})
	}
	// Watched only once walked, so that the walk itself is not counted.
	directories := map[int32]string{}
	for _, path := range found {
		if wd, err := syscall.InotifyAddWatch(fd, path, syscall.IN_OPEN|syscall.IN_CREATE|syscall.IN_MODIFY|syscall.IN_MOVED_TO|syscall.IN_DELETE); err == nil {
			relative, _ := filepath.Rel(root, path)
			directories[int32(wd)] = drawn.ReplaceAllString(relative, "*")
		}
	}
	var lock sync.Mutex
	counts := map[string]int{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buffer := make([]byte, 64*1024)
		for {
			n, err := queue.Read(buffer)
			if err != nil {
				return
			}
			lock.Lock()
			for at := 0; at+syscall.SizeofInotifyEvent <= n; {
				event := (*syscall.InotifyEvent)(unsafe.Pointer(&buffer[at]))
				name := strings.TrimRight(string(buffer[at+syscall.SizeofInotifyEvent:at+syscall.SizeofInotifyEvent+int(event.Len)]), "\x00")
				at += syscall.SizeofInotifyEvent + int(event.Len)
				kind := "open"
				switch {
				case event.Mask&syscall.IN_CREATE != 0:
					kind = "create"
				case event.Mask&syscall.IN_MODIFY != 0:
					kind = "write"
				case event.Mask&syscall.IN_MOVED_TO != 0:
					kind = "replace"
				case event.Mask&syscall.IN_DELETE != 0:
					kind = "delete"
				}
				counts[kind+" "+filepath.Join(directories[event.Wd], drawn.ReplaceAllString(name, "*"))]++
			}
			lock.Unlock()
		}
	}()
	return func() map[string]int {
		_ = queue.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		<-done
		_ = queue.Close()
		return counts
	}
}

var call = regexp.MustCompile(`^(\d+)\s+(\w+)\((?:AT_FDCWD, )?(?:\d+, )?("[^"]*")?`)

// traced counts the syncs, the programs started, the connections made and the
// files opened by the engine and what it started, where strace may attach.
func traced(t *testing.T, state string, d *desktopModel, pid int) {
	t.Helper()
	output := filepath.Join(t.TempDir(), "trace")
	seconds := int(idle.Seconds())
	command := exec.Command("sudo", "-n", "timeout", "--signal=INT", strconv.Itoa(seconds+1), "strace", "-f",
		"-e", "trace=openat,fsync,fdatasync,execve,connect", "-o", output, "-p", strconv.Itoa(pid))
	var complaint strings.Builder
	command.Stderr = &complaint
	if err := command.Start(); err != nil {
		t.Logf("IDLE %s | strace: NOT MEASURED, %v", state, err)
		return
	}
	d.run(t, *idle+2*time.Second)
	_ = command.Wait()
	read := exec.Command("sudo", "-n", "cat", output)
	raw, err := read.Output()
	if err != nil || len(raw) == 0 {
		t.Logf("IDLE %s | strace: NOT MEASURED, %v %s", state, err, complaint.String())
		return
	}
	counts := map[string]int{}
	for _, line := range strings.Split(string(raw), "\n") {
		found := call.FindStringSubmatch(line)
		if found == nil {
			continue
		}
		name := found[2]
		switch name {
		case "openat", "execve":
			path := strings.Trim(found[3], `"`)
			path = drawn.ReplaceAllString(strings.TrimPrefix(path, d.e.fx.root+"/"), "*")
			name += " " + path
		}
		counts[name]++
	}
	hour := func(n int) int { return int(float64(n) * float64(time.Hour) / float64(*idle)) }
	names := slices.SortedFunc(maps.Keys(counts), func(a, b string) int { return counts[b] - counts[a] })
	total := map[string]int{}
	for _, name := range names {
		word, _, _ := strings.Cut(name, " ")
		total[word] += counts[name]
	}
	for _, word := range slices.Sorted(maps.Keys(total)) {
		t.Logf("IDLE %s | syscall per hour: %d %s", state, hour(total[word]), word)
	}
	for n, name := range names {
		if n == 30 {
			break
		}
		t.Logf("IDLE %s | traced per hour: %d %s", state, hour(counts[name]), name)
	}
}
