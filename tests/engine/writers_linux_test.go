//go:build linux && amd64

package engine

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// settled waits for the answer of a request, or for the wire of a killed engine
// to end.
func (p *peer) settled(id string) (answered bool) {
	p.t.Helper()
	deadline := time.After(answerBound)
	for {
		select {
		case response, ok := <-p.responses:
			if !ok {
				return false
			}
			if response.Id != nil && *response.Id == id {
				return true
			}
		case <-deadline:
			p.t.Fatal("neither an answer nor the end of the wire")
		}
	}
}

// adds is the owner's choice of another folder.
func (fx *fixture) adds(t *testing.T, name string) wire.ComputerAuthorityChange {
	t.Helper()
	folder := filepath.Join(fx.root, name)
	must(t, os.MkdirAll(folder, 0o700))
	device, inode := identity(t, folder)
	access, root, label := "write", folder, name
	return wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace","access":"` + access + `"}`,
		Add: &wire.ComputerAuthorityAdd{Access: &access, Picked: &wire.FolderPicked{Answer: "chosen", Root: &root, Label: &label,
			Identity: &wire.FolderRootIdentity{Device: strconv.FormatUint(device, 10), Inode: strconv.FormatUint(inode, 10)}}}}
}

// writer is one live writer of the Access Store and the lifecycle files.
type writer struct {
	name string
	// begin brings an engine to just before the write. send then asks for it.
	begin func(t *testing.T, fx *fixture) (e *engine, client tunnel, send func() (*peer, string))
}

// removes says that the write takes a folder away.
func (w writer) removes() bool { return strings.HasPrefix(w.name, "folder remove") }

// connected is an engine whose connector serves one folder.
func connected(t *testing.T, fx *fixture) (*engine, tunnel) {
	t.Helper()
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	return e, client
}

var writers = []writer{
	{"folder add", func(t *testing.T, fx *fixture) (*engine, tunnel, func() (*peer, string)) {
		e, client := connected(t, fx)
		add := fx.adds(t, "second")
		return e, client, func() (*peer, string) { return e.peer, e.start("computer.authority.change", add, "add") }
	}},
	{"folder remove, connector running", func(t *testing.T, fx *fixture) (*engine, tunnel, func() (*peer, string)) {
		e, client := connected(t, fx)
		return e, client, func() (*peer, string) { return e.peer, e.start("computer.authority.change", fx.takeAway(), "remove") }
	}},
	{"folder remove, connector stopped", func(t *testing.T, fx *fixture) (*engine, tunnel, func() (*peer, string)) {
		e, client := connected(t, fx)
		if got := e.stops("halt"); got != "done" {
			t.Fatal("stop:", got)
		}
		return e, client, func() (*peer, string) { return e.peer, e.start("computer.authority.change", fx.takeAway(), "remove") }
	}},
	{"owner Stop", func(t *testing.T, fx *fixture) (*engine, tunnel, func() (*peer, string)) {
		e, client := connected(t, fx)
		return e, client, func() (*peer, string) {
			until := soon(answerBound)
			return e.peer, e.start("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner", DeadlineMillis: &until}, "stop")
		}
	}},
	{"owner Start", func(t *testing.T, fx *fixture) (*engine, tunnel, func() (*peer, string)) {
		e, client := connected(t, fx)
		if got := e.stops("halt"); got != "done" {
			t.Fatal("stop:", got)
		}
		return e, client, func() (*peer, string) {
			return e.peer, e.start("computer.connector.start", wire.ComputerConnectorStart{Kind: "start"}, "again")
		}
	}},
	{"edit admission", func(t *testing.T, fx *fixture) (*engine, tunnel, func() (*peer, string)) {
		fx.write(t, "workspace/status.txt", before)
		e, client := connected(t, fx)
		c := e.joins()
		c.discover()
		return e, client, func() (*peer, string) {
			return c.peer, c.start("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation)
		}
	}},
}

// remains names what stands in the directories a write goes through: the Access
// Store and the launch root's lifecycle markers.
func (fx *fixture) remains(t *testing.T) string {
	t.Helper()
	found := []string{}
	for _, directory := range []string{filepath.Join(fx.profile, "computer"), filepath.Join(fx.state, "secure-mcp-connector", "computer-authority", "mcp-lifecycle")} {
		must(t, filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if path != directory && entry.IsDir() {
				return filepath.SkipDir
			}
			if entry.Type().IsRegular() {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				name := entry.Name()
				for _, prefix := range []string{"prepared-", "revoked-", "active-", ".writing-"} {
					if strings.HasPrefix(name, prefix) {
						name = prefix + "*"
					}
				}
				found = append(found, fmt.Sprintf("%s(%d)", name, info.Size()))
			}
			return nil
		}))
	}
	slices.Sort(found)
	return strings.Join(slices.Compact(found), " ")
}

// temporaries are the unpublished files of the Access Store's writes.
func (fx *fixture) temporaries(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(fx.profile, "computer", ".*.tmp"))
	must(t, err)
	return found
}

// recovers is the next start over what a writer left, which the closed
// profile's recovery reads as it stands: it serves, none of the
// writes' temporaries is left, and the owner adds a folder, starts the
// connector, takes the folder away and stops. removed says that the writer took
// a folder away, which is withheld there where it was not saved.
func (fx *fixture) recovers(t *testing.T, client tunnel, removed bool) {
	t.Helper()
	if err := fx.recovery(t); err != nil {
		t.Error("the recovery refuses what was left:", err, fx.remains(t))
	}
	next := fx.start(t)
	state, _ := next.publishesNext(removed)
	if found := fx.temporaries(t); len(found) != 0 {
		t.Error("temporaries after the next start:", found)
	}
	next.push(client, false)
	added := next.changed(next.ok("computer.authority.change", fx.adds(t, "third"), "add-third"))
	first := next.starts("start", "recover")
	t.Logf("next start: served %s; add: %s %s; start: %s", state.Served, added.Status, value(added.Code), first)
	if added.Status != "done" || first != "done" {
		t.Fatalf("the next start does not recover: %s", fx.remains(t))
	}
	fx.folder = value(added.WorkspaceId)
	next.authority("take-third", fx.takeAway())
	if got := next.stops("stop-next"); got != "done" {
		t.Fatal("the next Stop:", got)
	}
	next.end(t)
}

// dropped ends the test's hold of an engine that was killed, or kills it.
func (e *engine) dropped(t *testing.T) {
	t.Helper()
	select {
	case <-e.exited:
		e.ended = true
		_ = e.input.Close()
	case <-time.After(100 * time.Millisecond):
		e.kill(t)
	}
}

// Every live writer of the Access Store and the lifecycle files, killed before
// any one of its changes to the disk that tells, leaves a profile the next start
// recovers.
func TestAWriterKilledAtAnyChangeIsRecovered(t *testing.T) {
	t.Parallel()
	for _, writer := range writers {
		t.Run(writer.name, func(t *testing.T) {
			t.Parallel()
			run := func(t *testing.T, nth int) []string {
				fx := newFixture(t)
				trace := &tracing{root: fx.state}
				fx.starter = trace.starts
				e, client, send := writer.begin(t, fx)
				trace.arm(nth)
				to, id := send()
				answered := to.settled(id)
				made := trace.disarm()
				last := "nothing"
				if nth > 0 && len(made) >= nth {
					last = made[nth-1]
				}
				e.dropped(t)
				fx.starter = nil
				if nth > 0 {
					t.Logf("killed before: %s; answered: %t; left: %s", last, answered, fx.remains(t))
					fx.recovers(t, client, writer.removes())
				}
				return made
			}
			all := run(t, 0)
			t.Logf("%d changes:\n%s", len(all), strings.Join(all, "\n"))
			for nth := 1; nth <= len(all); nth++ {
				t.Run(fmt.Sprintf("%03d", nth), func(t *testing.T) {
					t.Parallel()
					run(t, nth)
				})
			}
		})
	}
}

// The same with each file limited while the writer runs: a write over the limit
// fails EFBIG.
func TestAWriterOverAFileSizeLimitIsRecovered(t *testing.T) {
	t.Parallel()
	for _, writer := range writers {
		for _, size := range []uint64{0, 64, 1024} {
			t.Run(fmt.Sprintf("%s/%d", writer.name, size), func(t *testing.T) {
				t.Parallel()
				fx := newFixture(t)
				e, client, send := writer.begin(t, fx)
				e.fills(t, size)
				to, id := send()
				answered := to.settled(id)
				e.dropped(t)
				t.Logf("limit %d; answered: %t; left: %s", size, answered, fx.remains(t))
				fx.recovers(t, client, writer.removes())
			})
		}
	}
}
