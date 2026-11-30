//go:build darwin

package mutation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A rig is a disposable profile state root, farol-state/go-core/computer, holding
// a store written with the current codecs and aged by file mtimes. Retention
// runs on it with a fake wall clock; nothing here touches an installed profile.
type retainRig struct {
	t         *testing.T
	store     *retentionStore
	state     string
	root      Root
	selection SettledSelection
}

func newRig(t *testing.T, store *retentionStore) *retainRig {
	t.Helper()
	base, err := os.MkdirTemp("", "retain-rig-")
	if err != nil {
		t.Fatal(err)
	}
	if base, err = filepath.EvalSymlinks(base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	state := filepath.Join(base, "farol-state")
	computer := filepath.Join(state, "go-core", "computer")
	for _, dir := range []string{state, filepath.Join(state, "go-core"), computer, filepath.Join(computer, "mutations")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var s unix.Stat_t
	if err := unix.Lstat(computer, &s); err != nil {
		t.Fatal(err)
	}
	g := &retainRig{t: t, store: store, state: state, root: Root{Path: computer, Device: uint64(s.Dev), Inode: s.Ino, OwnerUID: s.Uid}, selection: store.selection}
	for n, e := range store.entries {
		path := filepath.Join(g.dir(), e.key)
		if err := os.WriteFile(path, e.raw, 0600); err != nil {
			t.Fatal(err)
		}
		m := store.members[n].mtime
		if err := os.Chtimes(path, m, m); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

func (g *retainRig) dir() string { return filepath.Join(g.root.Path, "mutations") }

// at is the fake wall clock of a start: the store's origin plus a duration.
func at(d time.Duration) time.Time { return clockOrigin.Add(d) }

func (g *retainRig) options(wall time.Time, tune ...func(*RetainOptions)) RetainOptions {
	o := RetainOptions{
		Selection: g.selection,
		now:       func() time.Time { return wall },
		born:      func() (time.Time, bool) { return clockBorn, true },
		delay:     -1,
		interval:  time.Millisecond,
	}
	for _, f := range tune {
		f(&o)
	}
	return o
}

// start opens the repository, runs one lifetime of retention and closes it.
func (g *retainRig) start(wall time.Time, tune ...func(*RetainOptions)) RetainResult {
	g.t.Helper()
	r, err := New(context.Background(), g.root)
	if err != nil {
		g.t.Fatal(err)
	}
	result := <-r.Retain(context.Background(), g.options(wall, tune...))
	if err := r.Close(); err != nil {
		g.t.Fatal(err)
	}
	return result
}

// open returns a repository with retention already started, for tests that
// write while a pass runs.
func (g *retainRig) open(wall time.Time, tune ...func(*RetainOptions)) (*Repository, <-chan RetainResult) {
	g.t.Helper()
	r, err := New(context.Background(), g.root)
	if err != nil {
		g.t.Fatal(err)
	}
	g.t.Cleanup(func() { _ = r.Close() })
	return r, r.Retain(context.Background(), g.options(wall, tune...))
}

// stored is the live store: key to bytes.
func (g *retainRig) stored() map[string][]byte {
	g.t.Helper()
	names, err := os.ReadDir(g.dir())
	if err != nil {
		g.t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, n := range names {
		raw, err := os.ReadFile(filepath.Join(g.dir(), n.Name()))
		if err != nil {
			g.t.Fatal(err)
		}
		out[n.Name()] = raw
	}
	return out
}

func (g *retainRig) retentionPath(parts ...string) string {
	return filepath.Join(append([]string{g.state, "retention"}, parts...)...)
}

// oldBuildAccepts is what 0.5.29 and 0.5.30 do with a store at fresh start:
// refuse above 4,096 files or 64 MiB, otherwise run the unchanged qualifier. The
// qualifier code and the walls are frozen in those builds.
func oldBuildAccepts(dir string, selection SettledSelection) error {
	names, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(names) > 4096 {
		return fmt.Errorf("old walls: %d names", len(names))
	}
	var total int64
	var entries []settledBytes
	for _, n := range names {
		raw, err := os.ReadFile(filepath.Join(dir, n.Name()))
		if err != nil {
			return err
		}
		total += int64(len(raw))
		entries = append(entries, settledBytes{key: n.Name(), raw: raw})
	}
	if total > 64<<20 {
		return fmt.Errorf("old walls: %d bytes", total)
	}
	_, err = qualifyProcessHistoryBoundedContext(context.Background(), entries, selection, len(entries))
	return err
}

// settleExpected applies the planner to a fixpoint at one trusted time, as the
// passes of one or more lifetimes do, and returns the keys that must be gone.
func settleExpected(t *testing.T, members []retentionMember, trust retentionTrust, policy retentionPolicy) map[string]bool {
	t.Helper()
	gone := map[string]bool{}
	for {
		plan := mustPlan(t, policy, trust, members)
		if !plan.pass || len(plan.groups) == 0 {
			return gone
		}
		for _, g := range plan.groups {
			for _, key := range g.keys {
				gone[key] = true
			}
		}
		members = slices.DeleteFunc(slices.Clone(members), func(m retentionMember) bool { return gone[m.key] })
	}
}

func keptAfter(t *testing.T, g *retainRig, trusted time.Time, policy retentionPolicy) (gone map[string]bool) {
	t.Helper()
	return settleExpected(t, g.store.members, retentionTrust{now: trusted, born: clockBorn, gate: retentionOpen}, policy)
}

// twoStarts runs the first start (the gate is closed) and the second, a day and
// a minute later; ages at the second are measured at trusted origin+24h.
const secondStart = 24*time.Hour + time.Minute

func TestRetainFirstStartDeletesNothing(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 1, 60))
	before := g.stored()
	result := g.start(at(0), func(o *RetainOptions) { o.policy = retentionPolicy{groups: 1} })
	if result.Gate != "first" || len(result.Reports) != 0 {
		t.Fatalf("first start: %+v", result)
	}
	if !equalStores(before, g.stored()) {
		t.Fatal("the first start changed the store")
	}
	raw, err := os.ReadFile(g.retentionPath("clock.json"))
	if err != nil || decodeRetentionClock(raw) == nil {
		t.Fatalf("clock.json: %v", err)
	}
}

func equalStores(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !bytes.Equal(v, b[k]) {
			return false
		}
	}
	return true
}

func TestRetainSecondStartPrunesSettledGroupsAndKeepsEverythingElseByteIdentical(t *testing.T) {
	for _, seed := range []uint64{2, 3, 4} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			g := newRig(t, newRetentionStore(t, seed, 80))
			policy := retentionPolicy{groups: 1}
			before := g.stored()
			g.start(at(0), func(o *RetainOptions) { o.policy = policy })
			result := g.start(at(secondStart), func(o *RetainOptions) { o.policy = policy })
			if result.Gate != "" || len(result.Reports) == 0 || result.Reports[0].Path != "swap" || result.Reports[0].Err != "" {
				t.Fatalf("second start: %+v", result)
			}
			t.Logf("reports: %+v", result.Reports)
			// Trusted time is origin plus the real elapsed time of one day,
			// never the minute above it: at most 24 h per start.
			gone := keptAfter(t, g, at(24*time.Hour), policy)
			if len(gone) == 0 {
				t.Fatal("the fixture prunes nothing")
			}
			after := g.stored()
			for key, raw := range before {
				if gone[key] {
					if _, ok := after[key]; ok {
						t.Fatalf("%s should be gone", key[:8])
					}
					continue
				}
				if !bytes.Equal(after[key], raw) {
					t.Fatalf("kept record %s changed", key[:8])
				}
			}
			if len(after) != len(before)-len(gone) {
				t.Fatalf("store has %d records, want %d", len(after), len(before)-len(gone))
			}
			if err := oldBuildAccepts(g.dir(), g.selection); err != nil {
				t.Fatalf("an old build refuses the pruned store: %v", err)
			}
			// Nothing is left behind: no run directory and no stage files.
			if entries, _ := os.ReadDir(g.retentionPath("mutations")); len(entries) != 0 {
				t.Fatalf("run directories left: %v", entries)
			}
		})
	}
}

var _ = errors.New
var _ = exec.Command
var _ = strings.Contains
var _ = sync.Mutex{}
var _ = syscall.Getpid
