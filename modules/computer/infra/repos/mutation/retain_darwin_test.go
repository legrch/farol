//go:build darwin

package mutation

import (
	"bytes"
	"context"
	"encoding/json"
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

	domain "github.com/legrch/farol/modules/computer/domain/mutation"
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

// addAged stores one group whose newest member is exactly age old.
func (s *retentionStore) addAged(age time.Duration, protected bool, records ...retentionRecord) {
	truth := retentionTruth{protected: protected, age: age}
	for _, r := range records {
		s.entries = append(s.entries, settledBytes{key: r.key, raw: bytes.Clone(r.raw)})
		s.members = append(s.members, retentionMember{key: r.key, size: int64(len(r.raw)), mtime: clockOrigin.Add(-age), protected: protected, links: r.links})
		truth.keys = append(truth.keys, r.key)
	}
	slices.Sort(truth.keys)
	s.groups = append(s.groups, truth)
}

func newEmptyStore(t *testing.T, seed uint64) *retentionStore {
	s := newRetentionStore(t, seed, 0)
	return s
}

// settledMutation is one completed owner mutation: a group of one record.
func (s *retentionStore) settledMutation(i int) retentionRecord {
	_, _, owner := ownerFixture(s.t)
	b := owner.Binding()
	b.Identity.OperationID = fmt.Sprintf("bulk-%d", i)
	state, err := domain.NewPrepared(b)
	s.must(err)
	state, err = state.Complete(domain.Receipt{Operation: domain.WriteKind, RelativePath: "file.md", Bytes: 12, AfterSHA256: strings.Repeat("b", 64)})
	s.must(err)
	raw, err := encode(state)
	s.must(err)
	key, err := recordKey(b.Identity)
	s.must(err)
	return retentionRecord{key: key, raw: raw}
}

// outputTerminal is a settled Shell terminal with one output chunk.
func (s *retentionStore) outputTerminal(i, size int) []retentionRecord {
	value := terminalValue(bytes.Repeat([]byte{byte(i)}, size), nil)
	value.Intent.OperationID = fmt.Sprintf("terminal-%d", i)
	raw, chunks, err := encodeProcessTerminal(value)
	s.must(err)
	key, err := recordKey(processIdentity(value.Scope, value.Intent.OperationID))
	s.must(err)
	records := []retentionRecord{{key: key, raw: raw}}
	for _, chunk := range chunks {
		records = append(records, retentionRecord{key: chunk.key, raw: chunk.raw, links: []string{key}})
	}
	return records
}

// bulkStore is a store of the owner's observed shape: about 1.2 files and 9 KiB
// per record. retained records are young; old settled single records are the
// prunable ones.
func bulkStore(t *testing.T, retained, old int) *retentionStore {
	s := newEmptyStore(t, 99)
	for i := 0; i < retained; i++ {
		age := time.Hour + time.Duration(i%1000)*time.Minute
		if i%5 == 0 {
			s.addAged(age, false, s.outputTerminal(i, 40000)...)
		} else {
			s.addAged(age, false, s.settledMutation(i))
		}
	}
	for i := 0; i < old; i++ {
		s.addAged(20*day+time.Duration(i)*time.Minute, false, s.settledMutation(retained+i))
	}
	return s
}

func TestRetainSkipVersionFiveThousandRecordsOverSixtyDays(t *testing.T) {
	store := newRetentionStore(t, 41, 2600)
	// The protected groups the fixture must prove survive stay under 30 days.
	for i := range store.members {
		if m := &store.members[i]; m.protected && clockOrigin.Sub(m.mtime) > 27*day {
			m.mtime = clockOrigin.Add(-20 * day)
		}
	}
	if n := len(store.entries); n < 5000 {
		t.Fatalf("fixture has %d records, want at least 5,000", n)
	}
	g := newRig(t, store)
	before := g.stored()
	policy := retentionPolicy{}
	// The expected store is the planner applied start by start, as the lifetimes
	// do: a group that turns eight days old at a later start is judged then.
	remaining := slices.Clone(store.members)
	gone := map[string]bool{}
	for start := 0; start < 8; start++ {
		wall := at(time.Duration(start) * secondStart)
		result := g.start(wall, func(o *RetainOptions) { o.policy = policy })
		if start >= 1 {
			trust := retentionTrust{now: at(time.Duration(start) * 24 * time.Hour), born: clockBorn, gate: retentionOpen}
			for key := range settleExpected(t, remaining, trust, policy) {
				gone[key] = true
			}
			remaining = slices.DeleteFunc(remaining, func(m retentionMember) bool { return gone[m.key] })
		}
		if start >= 1 && len(result.Reports) == 0 && start >= 3 {
			break
		}
		t.Logf("start %d: %+v", start, result)
		for _, rep := range result.Reports {
			if rep.Err != "" {
				t.Fatalf("start %d: %+v", start, rep)
			}
		}
	}
	after := g.stored()
	if len(gone) < 1000 {
		t.Fatalf("only %d records prunable: the fixture does not exercise the passes", len(gone))
	}
	for key, raw := range before {
		if gone[key] {
			if _, ok := after[key]; ok {
				t.Fatalf("settled record %s older than 7 days survived", key[:8])
			}
			continue
		}
		if !bytes.Equal(after[key], raw) {
			t.Fatalf("record %s changed or vanished", key[:8])
		}
	}
	if err := oldBuildAccepts(g.dir(), g.selection); err != nil {
		t.Fatalf("old build refuses the pruned store: %v", err)
	}
	// Every protected group, the unknown write terminal, the v4 intent and the
	// outcome_unknown records among them, is byte-identical.
	protected := 0
	for n, e := range store.entries {
		if store.members[n].protected {
			protected++
			if !bytes.Equal(after[e.key], e.raw) {
				t.Fatalf("protected record %s is not byte-identical", e.key[:8])
			}
		}
	}
	if protected == 0 {
		t.Fatal("the fixture holds no protected record")
	}
	t.Logf("records %d -> %d, protected kept %d", len(before), len(after), protected)
}

// protectedKinds are the kinds doc 39 lists as outliving settled history.
func protectedKinds(t *testing.T, store *retentionStore) map[string]bool {
	t.Helper()
	seen := map[string]bool{}
	exists := func(string) bool { return true }
	for n, e := range store.entries {
		if !store.members[n].protected {
			continue
		}
		var header struct {
			Version uint8  `json:"schemaVersion"`
			Kind    string `json:"kind"`
		}
		var skip struct {
			Record any `json:"record"`
		}
		_ = skip
		raw := e.raw
		if err := decodeStrict(raw, &struct {
			Version uint8           `json:"schemaVersion"`
			Kind    string          `json:"kind"`
			Record  json.RawMessage `json:"record"`
		}{}); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &header); err != nil {
			t.Fatal(err)
		}
		rec, err := classifyRetained(store.selection, e.key, raw, exists)
		if err != nil || !rec.protected {
			continue
		}
		seen[fmt.Sprintf("%d/%s", header.Version, header.Kind)] = true
	}
	return seen
}

func TestRetainProtectedKindsSurviveTwentyNineDaysAndExpireWithAuditAtThirtyOne(t *testing.T) {
	store := newRetentionStore(t, 5, 500)
	kinds := protectedKinds(t, store)
	for _, want := range []string{"4/workspace_connector_process", "6/workspace_connector_process_terminal", "2/workspace_owner_mutation", "7/workspace_owner_selftest_scratch"} {
		if !kinds[want] {
			t.Fatalf("the fixture has no protected %s (have %v)", want, kinds)
		}
	}
	trusted := at(24 * time.Hour)
	setAge := func(g *retainRig, age time.Duration) {
		for n, e := range store.entries {
			if !store.members[n].protected {
				continue
			}
			m := trusted.Add(-age)
			if err := os.Chtimes(filepath.Join(g.dir(), e.key), m, m); err != nil {
				t.Fatal(err)
			}
			store.members[n].mtime = m
		}
	}
	// Only the protected groups; settled ones would drive the passes themselves.
	var protectedOnly []settledBytes
	var members []retentionMember
	for n, e := range store.entries {
		if store.members[n].protected {
			protectedOnly = append(protectedOnly, e)
			members = append(members, store.members[n])
		}
	}
	store.entries, store.members = protectedOnly, members
	for _, tc := range []struct {
		name    string
		age     time.Duration
		expired bool
	}{{"29 days", 29 * day, false}, {"31 days", 31 * day, true}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t, store)
			setAge(g, tc.age)
			before := g.stored()
			policy := retentionPolicy{groups: 1}
			// The first start never prunes or expires, whatever the age.
			g.start(at(0), func(o *RetainOptions) { o.policy = policy })
			if !equalStores(before, g.stored()) {
				t.Fatal("the first start touched protected records")
			}
			// Under 24 h of trusted time since the first start: still closed.
			g.start(at(23*time.Hour), func(o *RetainOptions) { o.policy = policy })
			if !equalStores(before, g.stored()) {
				t.Fatal("expiry ran before two starts a day apart")
			}
			result := g.start(at(secondStart), func(o *RetainOptions) { o.policy = policy })
			after := g.stored()
			if !tc.expired {
				if !equalStores(before, after) || len(result.Reports) != 0 {
					t.Fatalf("a protected record at %s was touched: %+v", tc.name, result)
				}
				if _, err := os.Stat(g.retentionPath("audit")); err == nil {
					t.Fatal("an audit log exists though nothing expired")
				}
				return
			}
			if len(after) != 0 {
				t.Fatalf("%d protected records survived 31 days", len(after))
			}
			if len(result.Reports) == 0 || result.Reports[0].Expired == 0 || result.Reports[0].Err != "" {
				t.Fatalf("no expiry reported: %+v", result)
			}
			logged := auditBytes(t, g)
			for key, raw := range before {
				if got, ok := logged[key]; !ok || !bytes.Equal(got, raw) {
					t.Fatalf("expired record %s is not in the audit log byte for byte", key[:8])
				}
			}
		})
	}
}

// auditBytes reads every audit segment and returns the retained bytes by key.
func auditBytes(t *testing.T, g *retainRig) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	entries, err := os.ReadDir(g.retentionPath("audit"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range entries {
		raw, err := os.ReadFile(g.retentionPath("audit", f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
			var e auditEntry
			if err := json.Unmarshal(line, &e); err != nil {
				t.Fatalf("audit line: %v", err)
			}
			for _, m := range e.Group {
				if e.Retained {
					out[m.Key] = m.Raw
				}
			}
		}
	}
	return out
}

var _ = errors.New
var _ = exec.Command
var _ = sync.Mutex{}
var _ = syscall.Getpid
var _ = strings.Contains
