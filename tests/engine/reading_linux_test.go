//go:build linux

package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A start reads everything the store holds before it answers the handshake. The
// desktop gives that answer a fixed time and starts it again each time the
// engine says, on its diagnostics, that the count of what it read grew. These
// hold the product's own binary to that: over a slow volume, over one that stops
// answering and, where asked, over a large journal with cold caches.
//
//	go test ./tests/engine -run LargeJournal -v -timeout=20m -args -journal=365000 -cold
var (
	journalRecords = flag.Int("journal", 0, "start over a journal of this many records and report what the start said")
	journalCold    = flag.Bool("cold", false, "drop the kernel's caches before that start; needs root or a password-free sudo")
)

// startBound is the desktop's time for a start that says nothing more.
const startBound = 15 * time.Second

var readingLine = regexp.MustCompile(`^farol-reading ([0-9]+)$`)

// told is what the engine wrote on its diagnostics.
type told struct {
	mu   sync.Mutex
	all  bytes.Buffer
	read int // how much of it was looked at
	most uint64
	grew chan uint64
}

func (s *told) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all.Write(p)
	for {
		end := bytes.IndexByte(s.all.Bytes()[s.read:], '\n')
		if end < 0 {
			return len(p), nil
		}
		line := s.all.Bytes()[s.read : s.read+end]
		s.read += end + 1
		match := readingLine.FindSubmatch(line)
		if match == nil {
			continue
		}
		if count, err := strconv.ParseUint(string(match[1]), 10, 64); err == nil && count > s.most {
			s.most = count
			select {
			case s.grew <- count:
			default:
			}
		}
	}
}

func (s *told) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all.String()
}

// hears makes the next engines of the fixture write their diagnostics here, and
// keeps whatever else changes how they start.
func (fx *fixture) hears() *told {
	said := &told{grew: make(chan uint64, 4096)}
	wrapped := fx.wrap
	fx.wrap = func(t *testing.T, command *exec.Cmd) func() {
		command.Stderr = said
		if wrapped != nil {
			return wrapped(t, command)
		}
		return func() {}
	}
	return said
}

// waited is the handshake as the desktop waits for it.
type waited struct {
	answered      bool
	took, longest time.Duration // the whole wait, and the longest with no news
	said          int           // how often the count grew
}

func (e *engine) waits(t *testing.T, id string, said *told) (w waited) {
	t.Helper()
	begun := time.Now()
	last := begun
	quiet := time.NewTimer(startBound)
	defer quiet.Stop()
	news := func() {
		w.longest, last = max(w.longest, time.Since(last)), time.Now()
	}
	for {
		select {
		case <-said.grew:
			news()
			w.said++
			quiet.Reset(startBound)
		case response, ok := <-e.responses:
			if !ok || response.Id == nil || *response.Id != id {
				t.Fatalf("the wire ended or answered something else: %s", said)
			}
			news()
			e.pending[id] = response
			w.answered, w.took = true, time.Since(begun)
			return w
		case <-quiet.C:
			news()
			w.took = time.Since(begun)
			return w
		}
	}
}

// journal is a fixture whose journal holds this many settled writes: one that
// the engine made, and copies of its record under other operation IDs.
func journal(t *testing.T, records int) *fixture {
	t.Helper()
	fx, e, c, _ := writing(t)
	completed(t, c.ok("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation), "status.txt")
	e.kill(t)
	directory := filepath.Join(fx.profile, "computer", "mutations")
	entries, err := os.ReadDir(directory)
	must(t, err)
	if len(entries) != 1 {
		t.Fatalf("records: %v", entries)
	}
	made, err := os.ReadFile(filepath.Join(directory, entries[0].Name()))
	must(t, err)
	var held struct {
		Record struct {
			Identity struct{ Scope, OperationID, OwnerID, ProfileID, ComputerID string }
		}
	}
	must(t, json.Unmarshal(made, &held))
	of := held.Record.Identity
	field := func(id string) []byte { return []byte(`"operationId":"` + id + `"`) }
	if of.Scope != "external-connector" || !bytes.Contains(made, field(of.OperationID)) {
		t.Fatalf("not a connector's record: %s", made)
	}
	key := func(id string) string {
		raw, err := json.Marshal([]string{"external-connector-v3", id, of.OwnerID, of.ProfileID, of.ComputerID})
		must(t, err)
		sum := sha256.Sum256(raw)
		return hex.EncodeToString(sum[:]) + ".json"
	}
	if key(of.OperationID) != entries[0].Name() {
		t.Fatalf("the record's name is not made as here: %s", entries[0].Name())
	}
	for n := 1; n < records; n++ {
		id := "copy-" + strconv.Itoa(n)
		must(t, os.WriteFile(filepath.Join(directory, key(id)), bytes.Replace(made, field(of.OperationID), field(id), 1), 0600))
	}
	unix.Sync()
	return fx
}

// volume is a disk under the journal that takes its time over each record, and
// after so many of them answers no more.
type volume struct {
	each   time.Duration
	after  int // 0: it never stops
	opened int
}

// wrap starts the engine under the fault port's filter and answers for this
// volume instead.
func (v *volume) wrap(t *testing.T, command *exec.Cmd) func() {
	t.Helper()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	must(t, err)
	theirs := os.NewFile(uintptr(pair[1]), "volume")
	self, err := os.Executable()
	must(t, err)
	command.Args = append([]string{faultName, command.Path}, command.Args[1:]...)
	command.Path, command.ExtraFiles = self, []*os.File{theirs}
	return func() {
		t.Helper()
		defer unix.Close(pair[0])
		must(t, theirs.Close())
		listener, err := received(pair[0])
		if err != nil {
			t.Fatal("no filter for the engine: ", err)
		}
		go v.serve(listener)
	}
}

func (v *volume) serve(listener int) {
	var late sync.WaitGroup
	defer func() { late.Wait(); _ = unix.Close(listener) }()
	answer := func(id uint64) {
		reply := verdict{ID: id, Flags: unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE}
		_, _, _ = unix.Syscall(unix.SYS_IOCTL, uintptr(listener), unix.SECCOMP_IOCTL_NOTIF_SEND, uintptr(unsafe.Pointer(&reply)))
	}
	for {
		ready := []unix.PollFd{{Fd: int32(listener), Events: unix.POLLIN}}
		if _, err := unix.Poll(ready, -1); err != nil && err != unix.EINTR {
			return
		}
		if ready[0].Revents&unix.POLLIN == 0 {
			if ready[0].Revents != 0 {
				return
			}
			continue
		}
		var n notice
		if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(listener), unix.SECCOMP_IOCTL_NOTIF_RECV, uintptr(unsafe.Pointer(&n))); errno != 0 {
			continue // The caller died.
		}
		call := trapped{notice: n, thread: strconv.Itoa(int(n.Process))}
		if uintptr(n.Call) != unix.SYS_OPENAT || !journaled(call.named(0, 1)) {
			answer(n.ID)
			continue
		}
		if v.opened++; v.after != 0 && v.opened > v.after {
			continue // Never answered: its caller waits until it is killed.
		}
		late.Go(func() {
			time.Sleep(v.each)
			answer(n.ID)
		})
	}
}

// journaled says whether the file is a record of the journal.
func journaled(file string) bool {
	name := filepath.Base(file)
	return filepath.Base(filepath.Dir(file)) == "mutations" && len(name) == 69 && strings.HasSuffix(name, ".json")
}

// A read that moves is waited for past the desktop's time for a silent one, and
// the store then serves.
func TestAStartOverASlowVolumeSaysThatItReads(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		records int
		each    time.Duration
	}{
		{"a large journal", 3400, 40 * time.Millisecond},
		// The staging baseline reads only a journal this small, one record after
		// another.
		{"a small journal on a slower one", 100, 200 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := journal(t, c.records)
			fx.wrap = (&volume{each: c.each}).wrap
			said := fx.hears()
			e := fx.launch(t)
			id := e.start("core.handshake", greeting(), "")
			w := e.waits(t, id, said)
			if !w.answered {
				t.Fatalf("given up after %s, %s without news: %s", w.took, w.longest, said)
			}
			t.Logf("answered after %s; the count grew %d times, at most %s apart", w.took, w.said, w.longest)
			if w.took < startBound || w.said < 5 || w.longest > startBound/2 {
				t.Fatalf("not a long read that kept saying so: %+v", w)
			}
			e.greeted(t, e.outcome(id))
			e.ok("computer.launch.observe", struct{}{}, "")
		})
	}
}

// A read that stops is not waited for longer than a silent start.
func TestAStartOverAVolumeThatStopsAnsweringStandsStill(t *testing.T) {
	t.Parallel()
	const records = 1500
	fx := journal(t, records)
	fx.wrap = (&volume{each: 20 * time.Millisecond, after: records / 2}).wrap
	said := fx.hears()
	e := fx.launch(t)
	// The desktop ends such a start; nothing but a kill reaches that read.
	defer e.kill(t)
	id := e.start("core.handshake", greeting(), "")
	w := e.waits(t, id, said)
	if w.answered {
		t.Fatalf("answered over a volume that stopped: %s", said)
	}
	if w.said == 0 || w.longest < startBound {
		t.Fatalf("not a read that moved and then stood: %+v: %s", w, said)
	}
	t.Logf("given up after %s; the count stood", w.took)
}

// A start over little says nothing of its reading, so that an older desktop and
// a person see no difference.
func TestAShortStartSaysNothingOfItsReading(t *testing.T) {
	t.Parallel()
	fx := journal(t, 3)
	said := fx.hears()
	e := fx.start(t)
	e.end(t)
	if strings.Contains(said.String(), "farol-reading") {
		t.Fatalf("said %q", said)
	}
}

// The measurement over a large journal: it must be answered, however long it
// takes.
func TestAStartOverALargeJournal(t *testing.T) {
	if *journalRecords == 0 {
		t.Skip("name a size with -args -journal=N")
	}
	begun := time.Now()
	fx := journal(t, *journalRecords)
	t.Logf("%d records written in %s", *journalRecords, time.Since(begun))
	said := fx.hears()
	for _, caches := range []string{"first", "second"} {
		if *journalCold && caches == "first" {
			drop(t)
			caches = "cold"
		}
		said.mu.Lock()
		said.all.Reset()
		said.read, said.most = 0, 0
		said.mu.Unlock()
		for len(said.grew) != 0 {
			<-said.grew
		}
		e := fx.launch(t)
		id := e.start("core.handshake", greeting(), "")
		w := e.waits(t, id, said)
		t.Logf("%s start: answered=%t after %s; the count grew %d times to %d, at most %s apart",
			caches, w.answered, w.took, w.said, said.most, w.longest)
		if !w.answered {
			t.Fatalf("given up: %s", said)
		}
		e.greeted(t, e.outcome(id))
		e.kill(t)
	}
}

// drop empties the kernel's caches of file data and of names.
func drop(t *testing.T) {
	t.Helper()
	unix.Sync()
	const control = "/proc/sys/vm/drop_caches"
	if os.WriteFile(control, []byte("3"), 0) == nil {
		return
	}
	command := exec.Command("sudo", "-n", "tee", control)
	command.Stdin = strings.NewReader("3")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("the caches were not dropped: %v: %s", err, out)
	}
}
