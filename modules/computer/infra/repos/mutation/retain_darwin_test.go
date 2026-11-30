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

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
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

// repo opens the repository without starting retention, so a fault hook can use it.
func (g *retainRig) repo() *Repository {
	g.t.Helper()
	r, err := New(context.Background(), g.root)
	if err != nil {
		g.t.Fatal(err)
	}
	g.t.Cleanup(func() { _ = r.Close() })
	return r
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

func eagerPolicy(o *RetainOptions) { o.policy = retentionPolicy{groups: 1} }

// noPasses runs recovery and housekeeping but never triggers a pass.
func noPasses(o *RetainOptions) {
	o.policy = retentionPolicy{groups: 1 << 30, bytes: 1 << 60, overdue: 100000 * day}
}

func TestRetainReplayShellRecordIsGuardedForSevenDaysThenPrunedAndReserveTakesTheKey(t *testing.T) {
	for _, tc := range []struct {
		name     string
		age      time.Duration
		reserved bool
	}{{"6 days", 6 * day, false}, {"8 days", 8 * day, true}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t, newEmptyStore(t, 7))
			_, _, scope, intent := processFixture()
			intent.OperationID = "replayed-operation"
			intent.Seal.Write = true
			reserve := func() (*processReservationResult, error) {
				r, err := New(context.Background(), g.root)
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				a, err := r.ConnectorProcessReservation(scope)
				if err != nil {
					t.Fatal(err)
				}
				out, err := a.Reserve(context.Background(), intent)
				return &processReservationResult{out != nil && out.Status == processsvc.Reserved}, err
			}
			if out, err := reserve(); err != nil || !out.reserved {
				t.Fatalf("first reserve: %+v %v", out, err)
			}
			r, err := New(context.Background(), g.root)
			if err != nil {
				t.Fatal(err)
			}
			value := terminalValue([]byte("done"), nil)
			value.Intent = intent
			if _, err := r.PublishProcessTerminal(context.Background(), value); err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			// Settle the whole group at the age under test, trusted time at start 2.
			trusted := at(24 * time.Hour)
			entries, _ := os.ReadDir(g.dir())
			for _, e := range entries {
				m := trusted.Add(-tc.age)
				if err := os.Chtimes(filepath.Join(g.dir(), e.Name()), m, m); err != nil {
					t.Fatal(err)
				}
			}
			g.start(at(0), eagerPolicy)
			g.start(at(secondStart), eagerPolicy)
			out, err := reserve()
			if tc.reserved != (err == nil && out.reserved) {
				t.Fatalf("at %s: reserved=%v err=%v, want reserved=%v", tc.name, out != nil && out.reserved, err, tc.reserved)
			}
			if !tc.reserved && len(g.stored()) == 0 {
				t.Fatal("the settled group was deleted inside the replay floor")
			}
		})
	}
}

type processReservationResult struct{ reserved bool }

func TestRetainClockForwardJumpsExpireNothingAndAClockBehindSkips(t *testing.T) {
	for _, jump := range []time.Duration{7 * day, 40 * day} {
		t.Run(fmt.Sprint(jump/day), func(t *testing.T) {
			store := newEmptyStore(t, 8)
			store.addAged(5*day, false, store.settledMutation(1))
			store.addAged(28*day+12*time.Hour, true, store.outputTerminalUnknown(2)...)
			g := newRig(t, store)
			before := g.stored()
			g.start(at(0), eagerPolicy)
			result := g.start(at(jump), eagerPolicy)
			if result.Gate != "" {
				t.Fatalf("gate %q", result.Gate)
			}
			if !equalStores(before, g.stored()) {
				t.Fatalf("a forward jump of %d days deleted or expired a record", jump/day)
			}
			// A clock behind the highest wall time seen skips every prune.
			result = g.start(at(jump-time.Hour), eagerPolicy)
			if result.Gate != "behind" || !equalStores(before, g.stored()) {
				t.Fatalf("clock behind: %+v", result)
			}
		})
	}
}

// outputTerminalUnknown is a write terminal whose process group is unconfirmed.
func (s *retentionStore) outputTerminalUnknown(i int) []retentionRecord {
	value := terminalValue([]byte("x"), nil)
	value.Intent.OperationID = fmt.Sprintf("unknown-%d", i)
	value.Intent.Seal.Write = true
	value.Observation.Supervisor = processsvc.SupervisorExited
	value.Observation.GroupCleanup, value.Observation.DescendantCleanup = processsvc.CleanupUnverified, processsvc.CleanupUnverified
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

func TestRetainMtimesOlderThanProfileCreationOrInTheFutureAreKept(t *testing.T) {
	store := newEmptyStore(t, 9)
	store.addAged(40*day, false, store.settledMutation(1)) // older than the profile
	store.addAged(-3*day, false, store.settledMutation(2)) // in the future
	store.addAged(20*day, false, store.settledMutation(3)) // a normal old record
	g := newRig(t, store)
	keep := func(o *RetainOptions) {
		eagerPolicy(o)
		o.born = func() (time.Time, bool) { return at(-30 * day), true }
	}
	g.start(at(0), keep)
	g.start(at(secondStart), keep)
	after := g.stored()
	if len(after) != 2 {
		t.Fatalf("%d records left, want the two clamped ones", len(after))
	}
	for _, i := range []int{0, 1} {
		if _, ok := after[store.entries[i].key]; !ok {
			t.Fatalf("clamped record %d was deleted", i)
		}
	}
}

func TestRetainUnreadableBirthTimeClosesTheGate(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 10, 40))
	before := g.stored()
	tune := func(o *RetainOptions) {
		eagerPolicy(o)
		o.born = func() (time.Time, bool) { return time.Time{}, false }
	}
	g.start(at(0), tune)
	result := g.start(at(secondStart), tune)
	if result.Gate != "birth" || !equalStores(before, g.stored()) {
		t.Fatalf("unknown profile creation pruned: %+v", result)
	}
}

// ---- fault injection --------------------------------------------------

// TestRetainKillChild is the helper process of the fault-injection tests: it
// runs one lifetime of retention on the store named by the environment and kills
// itself, with SIGKILL, at the n-th hit of one named point.
func TestRetainKillChild(t *testing.T) {
	path := os.Getenv("RETAIN_KILL_ROOT")
	if path == "" {
		t.Skip("helper process of the fault-injection tests")
	}
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	var wall int64
	var nth, capacity int
	fmt.Sscan(os.Getenv("RETAIN_KILL_WALL"), &wall)
	fmt.Sscan(os.Getenv("RETAIN_KILL_NTH"), &nth)
	fmt.Sscan(os.Getenv("RETAIN_KILL_CAP"), &capacity)
	point := os.Getenv("RETAIN_KILL_POINT")
	hits := 0
	r, err := New(context.Background(), Root{Path: path, Device: uint64(s.Dev), Inode: s.Ino, OwnerUID: s.Uid})
	if err != nil {
		t.Fatal(err)
	}
	opts := RetainOptions{
		Selection: SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"},
		policy:    retentionPolicy{groups: 1},
		now:       func() time.Time { return time.Unix(0, wall) },
		born:      func() (time.Time, bool) { return clockBorn, true },
		delay:     -1, interval: time.Millisecond, capacity: capacity,
		fault: func(p string) {
			if p == point {
				hits++
				if hits == nth {
					_ = syscall.Kill(syscall.Getpid(), syscall.SIGKILL)
					select {}
				}
			}
		},
	}
	<-r.Retain(context.Background(), opts)
	_ = r.Close()
}

// killAt runs one lifetime in a child that dies at the n-th hit of point and
// reports whether it did.
func (g *retainRig) killAt(point string, nth int, wall time.Time, capacity int) bool {
	g.t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRetainKillChild$")
	cmd.Env = append(os.Environ(), "RETAIN_KILL_ROOT="+g.root.Path, "RETAIN_KILL_POINT="+point,
		fmt.Sprintf("RETAIN_KILL_NTH=%d", nth), fmt.Sprintf("RETAIN_KILL_WALL=%d", wall.UnixNano()), fmt.Sprintf("RETAIN_KILL_CAP=%d", capacity))
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGKILL {
			return true
		}
		g.t.Fatalf("child failed: %v", err)
	}
	if err != nil {
		g.t.Fatal(err)
	}
	return false
}

// hitCounts runs one lifetime in this process and counts every point it passes.
func hitCounts(t *testing.T, seed uint64, groups int, capacity int) map[string]int {
	g := newRig(t, newRetentionStore(t, seed, groups))
	g.start(at(0), eagerPolicy)
	counts := map[string]int{}
	g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.capacity = capacity
		o.fault = func(p string) { counts[p]++ }
	})
	return counts
}

func keySet(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// requireSubstore checks that after is original minus whole records only, every
// survivor byte-identical, and that an old build accepts it.
func requireSubstore(t *testing.T, g *retainRig, original, after map[string][]byte, label string) {
	t.Helper()
	for k, v := range after {
		if !bytes.Equal(original[k], v) {
			t.Fatalf("%s: record %s is not an original", label, k[:8])
		}
	}
	if err := oldBuildAccepts(g.dir(), g.selection); err != nil {
		t.Fatalf("%s: an old build refuses the store: %v", label, err)
	}
}

func runDirs(g *retainRig) []string {
	entries, _ := os.ReadDir(g.retentionPath("mutations"))
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestRetainKilledAtEveryStepLeavesTheOriginalOrTheVerifiedSetAndTheNextStartFinishes(t *testing.T) {
	const seed, groups = 21, 60
	counts := hitCounts(t, seed, groups, 0)
	for _, point := range []string{"s1", "clone", "backup-clone", "backup", "audit-append", "audit-written", "audit", "verified", "delta", "pre-swap", "post-swap", "post-flush"} {
		if counts[point] == 0 {
			t.Fatalf("the swap path never reached %q: %v", point, counts)
		}
	}
	var scenarios []string
	for point, n := range counts {
		for _, nth := range slices.Compact([]int{1, (n + 1) / 2, n}) {
			scenarios = append(scenarios, fmt.Sprintf("%s#%d", point, nth))
		}
	}
	slices.Sort(scenarios)
	for _, sc := range scenarios {
		t.Run(sc, func(t *testing.T) {
			var point string
			var nth int
			fmt.Sscanf(strings.Replace(sc, "#", " ", 1), "%s %d", &point, &nth)
			g := newRig(t, newRetentionStore(t, seed, groups))
			original := g.stored()
			g.start(at(0), eagerPolicy)
			t2 := retentionTrust{now: at(24 * time.Hour), born: clockBorn, gate: retentionOpen}
			t3 := retentionTrust{now: at(48 * time.Hour), born: clockBorn, gate: retentionOpen}
			gone2 := settleExpected(t, g.store.members, t2, retentionPolicy{groups: 1})
			if !g.killAt(point, nth, at(secondStart), 0) {
				t.Fatalf("the child was not killed at %s", sc)
			}
			after := g.stored()
			swapped := len(after) == len(original)-len(gone2)
			if len(after) != len(original) && !swapped {
				t.Fatalf("%s: the store is neither the original (%d) nor the verified set (%d): %d", sc, len(original), len(original)-len(gone2), len(after))
			}
			for k := range gone2 {
				if _, ok := after[k]; ok == swapped {
					t.Fatalf("%s: a pruned record is in the wrong state", sc)
				}
			}
			requireSubstore(t, g, original, after, sc)
			// The next start on this build recovers and finishes.
			g.start(at(2*secondStart), eagerPolicy)
			final := g.stored()
			requireSubstore(t, g, original, final, sc+" next start")
			gone3 := settleExpected(t, g.store.members, t3, retentionPolicy{groups: 1})
			rest := slices.DeleteFunc(slices.Clone(g.store.members), func(m retentionMember) bool { return gone2[m.key] })
			both := settleExpected(t, rest, t3, retentionPolicy{groups: 1})
			wantA, wantB := len(original)-len(gone3), len(original)-len(gone2)-len(both)
			if len(final) != wantA && len(final) != wantB {
				t.Fatalf("%s: final store has %d records, want %d or %d", sc, len(final), wantA, wantB)
			}
			if dirs := runDirs(g); len(dirs) != 0 {
				t.Fatalf("%s: run directories remain: %v", sc, dirs)
			}
		})
	}
}

func TestRetainRecoveryOfAbsentCorruptAndMismatchedPlans(t *testing.T) {
	const seed, groups = 22, 60
	for _, tc := range []struct {
		name, point string
		tamper      func(t *testing.T, run string)
		quarantined bool
	}{
		{"absent plan", "clone", func(t *testing.T, run string) {
			if err := os.Remove(filepath.Join(run, "plan.json")); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"corrupt plan", "clone", func(t *testing.T, run string) {
			if err := os.WriteFile(filepath.Join(run, "plan.json"), []byte("{not a plan"), 0600); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"mismatched plan after the swap", "post-swap", func(t *testing.T, run string) {
			raw, err := encodeRetainPlan(retainPlanFile{Version: 1, Class: retainClass, Original: retainInode{1, 1}, Stage: retainInode{2, 2}, Deleted: []string{}, Expired: []string{}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(run, "plan.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t, newRetentionStore(t, seed, groups))
			original := g.stored()
			g.start(at(0), eagerPolicy)
			if !g.killAt(tc.point, 1, at(secondStart), 0) {
				t.Fatal("not killed")
			}
			dirs := runDirs(g)
			if len(dirs) != 1 {
				t.Fatalf("run dirs %v", dirs)
			}
			run := g.retentionPath("mutations", dirs[0])
			held := 0
			if entries, err := os.ReadDir(filepath.Join(run, "tree")); err == nil {
				held = len(entries)
			}
			tc.tamper(t, run)
			before := g.stored()
			// Recovery alone, with no pass: a delay that never ends.
			g.start(at(2*secondStart), noPasses)
			if !equalStores(before, g.stored()) {
				t.Fatal("recovery wrote into the store")
			}
			quarantine, _ := os.ReadDir(g.retentionPath("quarantine"))
			if tc.quarantined != (len(quarantine) == 1) {
				t.Fatalf("quarantine holds %v, want quarantined=%v", quarantine, tc.quarantined)
			}
			if len(runDirs(g)) != 0 {
				t.Fatal("the run directory was not settled")
			}
			if tc.quarantined && held > 0 {
				// Nothing was deleted without proof: the stage or old tree is intact.
				entries, err := os.ReadDir(filepath.Join(g.retentionPath("quarantine"), quarantine[0].Name(), "tree"))
				if err != nil || len(entries) != held {
					t.Fatalf("the quarantined tree lost files: %d of %d (%v)", len(entries), held, err)
				}
			}
			// The next start still prunes: a quarantined plan does not switch retention off.
			g.start(at(3*secondStart), eagerPolicy)
			requireSubstore(t, g, original, g.stored(), tc.name)
			if len(g.stored()) >= len(original) {
				t.Fatalf("retention stopped after %s", tc.name)
			}
		})
	}
}

func TestRetainOccupiedQuarantineSkipsThisStartOnly(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 23, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	if !g.killAt("clone", 1, at(secondStart), 0) {
		t.Fatal("not killed")
	}
	run := g.retentionPath("mutations", runDirs(g)[0])
	if err := os.WriteFile(filepath.Join(run, "plan.json"), []byte("garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	slot := g.retentionPath("quarantine", "run-held")
	if err := os.MkdirAll(slot, 0700); err != nil {
		t.Fatal(err)
	}
	m := at(secondStart)
	if err := os.Chtimes(slot, m, m); err != nil {
		t.Fatal(err)
	}
	result := g.start(at(2*secondStart), eagerPolicy)
	if !equalStores(original, g.stored()) || len(runDirs(g)) != 1 {
		t.Fatalf("an occupied slot must skip retention and keep the run: %+v", result)
	}
}

// ---- the mutants of doc 39 ---------------------------------------------

func TestRetainCorruptStageIsNeverSwappedIn(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 24, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	result := g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.passes = 1
		hits := 0
		o.fault = func(point string) {
			if point != "clone" {
				return
			}
			if hits++; hits != 3 {
				return
			}
			dirs := runDirs(g)
			entries, _ := os.ReadDir(filepath.Join(g.retentionPath("mutations", dirs[0]), "tree"))
			victim := filepath.Join(g.retentionPath("mutations", dirs[0]), "tree", entries[0].Name())
			f, err := os.OpenFile(victim, os.O_WRONLY, 0)
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = f.WriteAt([]byte("{corrupt"), 0)
			f.Close()
		}
	})
	if !equalStores(original, g.stored()) {
		t.Fatalf("a stage that fails the qualifier was swapped in: %+v", result)
	}
	if len(result.Reports) != 1 || result.Reports[0].Err != "RETENTION_PASS_ABORTED" || len(runDirs(g)) != 0 {
		t.Fatalf("fail-open: %+v runs=%v", result.Reports, runDirs(g))
	}
}

func TestRetainRecordWrittenBetweenListingAndWindowSurvivesTheSwap(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 25, 60))
	g.start(at(0), eagerPolicy)
	var written [][]string
	r := g.repo()
	done := r.Retain(context.Background(), g.options(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.passes = 1
		o.fault = func(point string) {
			if point != "verified" {
				return
			}
			// Outside the mutex, after the stage was cloned and qualified.
			_, _, scope, intent := processFixture()
			a, err := r.ConnectorProcessReservation(scope)
			if err != nil {
				t.Error(err)
				return
			}
			for n := 0; n < 5; n++ {
				intent.OperationID = fmt.Sprintf("late-%d", n)
				out, err := a.Reserve(context.Background(), intent)
				if err != nil || out.Status != processsvc.Reserved {
					t.Errorf("late reserve: %v", err)
				}
				key, _ := recordKey(processIdentity(scope, intent.OperationID))
				written = append(written, []string{key})
			}
		}
	}))
	result := <-done
	if len(result.Reports) != 1 || result.Reports[0].Err != "" || result.Reports[0].Path != "swap" {
		t.Fatalf("pass: %+v", result.Reports)
	}
	after := g.stored()
	for _, w := range written {
		if _, ok := after[w[0]]; !ok {
			t.Fatalf("record %s written during the pass is lost", w[0][:8])
		}
	}
	// The repository keeps working on the swapped store: pins reopened.
	_, _, scope, intent := processFixture()
	a, _ := r.ConnectorProcessReservation(scope)
	intent.OperationID = "after-swap"
	if out, err := a.Reserve(context.Background(), intent); err != nil || out.Status != processsvc.Reserved {
		t.Fatalf("write after swap: %v", err)
	}
	if out, err := a.Reserve(context.Background(), intent); err != nil || out.Status != processsvc.Existing {
		t.Fatalf("read back after swap: %v", err)
	}
}

func TestRetainMoreThanSixtyFourNewRecordsAbortTheSwap(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 26, 60))
	g.start(at(0), eagerPolicy)
	r := g.repo()
	done := r.Retain(context.Background(), g.options(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.passes = 1
		o.fault = func(point string) {
			if point != "verified" {
				return
			}
			_, _, scope, intent := processFixture()
			a, _ := r.ConnectorProcessReservation(scope)
			for n := 0; n < retainDelta+1; n++ {
				intent.OperationID = fmt.Sprintf("flood-%d", n)
				if _, err := a.Reserve(context.Background(), intent); err != nil {
					t.Error(err)
				}
			}
		}
	}))
	result := <-done
	if len(result.Reports) != 1 || result.Reports[0].Err != "RETENTION_PASS_ABORTED" || len(runDirs(g)) != 0 {
		t.Fatalf("overflow: %+v", result.Reports)
	}
}

func TestRetainStageFileAndOrphanChunkAbortWithoutWriting(t *testing.T) {
	for _, name := range []string{".0123456789abcdef.json.tmp-0000000000000000", ""} {
		g := newRig(t, newRetentionStore(t, 27, 60))
		if name == "" {
			// An orphan output chunk: a chunk whose terminal is absent.
			store := g.store
			for n, e := range store.entries {
				var env processOutputEnvelope
				if decodeStrict(e.raw, &env) == nil && env.Kind == "workspace_connector_process_output" && validProcessParent(env.Record.Parent) {
					name = e.key
					_ = os.Remove(filepath.Join(g.dir(), env.Record.Parent))
					_ = n
					break
				}
			}
			if name == "" {
				t.Skip("no chunk in the fixture")
			}
		} else if err := os.WriteFile(filepath.Join(g.dir(), name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		before := g.stored()
		g.start(at(0), eagerPolicy)
		result := g.start(at(secondStart), eagerPolicy)
		// A stage file is not a record (the plan aborts); an orphan chunk is refused
		// by the unchanged qualifier before any plan is made.
		code := result.Reports[0].Err
		if !equalStores(before, g.stored()) || len(result.Reports) != 1 || (code != "RETENTION_STORE_NOT_CLOSED" && code != "RETENTION_STORE_NOT_QUALIFIED") {
			t.Fatalf("%q: %+v", name, result.Reports)
		}
	}
}

// ---- the unlink path ---------------------------------------------------

func TestRetainUnlinkPathKeepsOutputGroupsAndEveryIntermediateStateQualifies(t *testing.T) {
	for _, tc := range []struct {
		name     string
		capacity int
		noClone  bool
	}{{"above capacity", 1, false}, {"volume does not clone", 0, true}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t, newRetentionStore(t, 28, 120))
			original := g.stored()
			g.start(at(0), eagerPolicy)
			unlinks := 0
			result := g.start(at(secondStart), func(o *RetainOptions) {
				eagerPolicy(o)
				o.capacity, o.noClone = tc.capacity, tc.noClone
				// The hook qualifies the whole store after every unlink, which is the
				// test's cost, not the executor's: its window budget is lifted here.
				o.window = time.Hour
				o.fault = func(point string) {
					if point != "unlink" {
						return
					}
					// After every single unlink the store is one every build accepts.
					unlinks++
					if err := oldBuildAccepts(g.dir(), g.selection); err != nil {
						t.Errorf("intermediate state %d: %v", unlinks, err)
					}
				}
			})
			if unlinks == 0 || len(result.Reports) == 0 || result.Reports[0].Path != "unlink" || result.Reports[0].Err != "" {
				t.Fatalf("unlink path: unlinks=%d %+v", unlinks, result)
			}
			// Output groups (terminals with chunks) were all kept.
			after := g.stored()
			for n, e := range g.store.entries {
				kind, ok := retainKindOf(g.store, n)
				if ok && kind.swapOnly() && after[e.key] == nil {
					t.Fatalf("an output record %s was unlinked", e.key[:8])
				}
			}
			requireSubstore(t, g, original, after, tc.name)
			// No swap ran: no run directory was ever needed.
			if len(runDirs(g)) != 0 {
				t.Fatal("run directory left")
			}
		})
	}
}

// retainKindOf classifies stored entry n.
func retainKindOf(s *retentionStore, n int) (retainKind, bool) {
	rec, err := classifyRetained(s.selection, s.entries[n].key, s.entries[n].raw, func(string) bool { return true })
	return rec.kind, err == nil
}

// ---- the swap and the writer window -----------------------------------

func TestRetainCloseJoinsTheGoroutineAndStartsOnce(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 29, 40))
	g.start(at(0), eagerPolicy)
	r, err := New(context.Background(), g.root)
	if err != nil {
		t.Fatal(err)
	}
	first := r.Retain(context.Background(), g.options(at(secondStart), eagerPolicy, func(o *RetainOptions) { o.delay = time.Hour }))
	if res := <-r.Retain(context.Background(), g.options(at(secondStart))); res.Gate != "started" {
		t.Fatalf("second Retain: %+v", res)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first:
	default:
		t.Fatal("Close returned before the retention goroutine ended")
	}
}

func TestRetainWrongLayoutIsRefused(t *testing.T) {
	g := newRig(t, newEmptyStore(t, 30))
	other := filepath.Join(filepath.Dir(g.root.Path), "elsewhere")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(other, "mutations"), 0700); err != nil {
		t.Fatal(err)
	}
	var s unix.Stat_t
	if err := unix.Lstat(other, &s); err != nil {
		t.Fatal(err)
	}
	r, err := New(context.Background(), Root{Path: other, Device: uint64(s.Dev), Inode: s.Ino, OwnerUID: s.Uid})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if res := <-r.Retain(context.Background(), g.options(at(0))); res.Gate != "layout" {
		t.Fatalf("%+v", res)
	}
}

// ---- timing ------------------------------------------------------------

// timingRow runs one swap pass over a store of n retained records while a writer
// reserves new process keys, and returns the pass report. It fails when the
// writer window reaches 500 ms or a live write is lost or duplicated.
func timingRow(t *testing.T, retained int, force func(*RetainOptions)) (RetainReport, int, int64) {
	t.Helper()
	g := newRig(t, bulkStore(t, retained, 400))
	files := len(g.stored())
	var bytesTotal int64
	for _, v := range g.stored() {
		bytesTotal += int64(len(v))
	}
	g.start(at(0))
	_, _, scope, intent := processFixture()
	var r *Repository
	var done <-chan RetainResult
	tune := func(o *RetainOptions) {
		o.passes = 1
		if force != nil {
			force(o)
		}
	}
	r, done = g.open(at(secondStart), tune)
	a, err := r.ConnectorProcessReservation(scope)
	if err != nil {
		t.Fatal(err)
	}
	var written []string
	var result RetainResult
loop:
	for n := 0; ; n++ {
		if len(written) >= retainDelta/2 {
			// Enough live writes to stay under the 64-record delta however slow
			// the machine (the race detector multiplies a pass by ten).
			result = <-done
			break loop
		}
		select {
		case result = <-done:
			break loop
		case <-time.After(150 * time.Millisecond):
		}
		intent.OperationID = fmt.Sprintf("live-%d", n)
		out, err := a.Reserve(context.Background(), intent)
		if err != nil || out.Status != processsvc.Reserved {
			t.Fatalf("live write %d: %+v %v", n, out, err)
		}
		key, _ := recordKey(processIdentity(scope, intent.OperationID))
		written = append(written, key)
	}
	if len(result.Reports) != 1 || result.Reports[0].Err != "" {
		t.Fatalf("pass: %+v", result.Reports)
	}
	rep := result.Reports[0]
	if rep.Window >= retainWindow {
		t.Fatalf("writer window %v at %d records", rep.Window, retained)
	}
	after := g.stored()
	seen := map[string]bool{}
	for _, key := range written {
		if seen[key] {
			t.Fatalf("duplicate live write %s", key[:8])
		}
		seen[key] = true
		if _, ok := after[key]; !ok {
			t.Fatalf("live write %s lost", key[:8])
		}
	}
	if len(after) != files-rep.Records+len(written) {
		t.Fatalf("store has %d files, want %d - %d + %d", len(after), files, rep.Records, len(written))
	}
	t.Logf("TIMING records=%d files=%d MiB=%.1f path=%s pass=%v window=%v live-writes=%d retained=%d", retained, files, float64(bytesTotal)/(1<<20), rep.Path, rep.Duration, rep.Window, len(written), rep.Retained)
	return rep, len(written), bytesTotal
}

func TestRetainTimingAtTwoAndFiveThousandRetainedRecordsWithLiveWrites(t *testing.T) {
	sizes := []int{2000, 5000}
	if os.Getenv("RETAIN_TIMING_LARGE") != "" {
		sizes = append(sizes, 8000, 12000)
	}
	for _, n := range sizes {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			rep, _, _ := timingRow(t, n, nil)
			// The path follows the capacity in files: 12,000 records are 16,800
			// retained files, above the 16,384 cutoff.
			want := "swap"
			if rep.Retained > retainCapacity {
				want = "unlink"
			}
			if rep.Path != want {
				t.Fatalf("%d retained records (%d files) took the %s path, want %s", n, rep.Retained, rep.Path, want)
			}
			if rep.Duration > 60*time.Second {
				t.Fatalf("pass took %v", rep.Duration)
			}
		})
	}
	t.Run("unlink path at 5000", func(t *testing.T) {
		rep, _, _ := timingRow(t, 5000, func(o *RetainOptions) { o.capacity = 1 })
		if rep.Path != "unlink" {
			t.Fatalf("path %s", rep.Path)
		}
	})
}

func TestRetainAuditIsDurableBeforeTheSwapAndARetriedPassAppendsNothingTwice(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 34, 80))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	if !g.killAt("verified", 1, at(secondStart), 0) {
		t.Fatal("not killed after S3")
	}
	if !equalStores(original, g.stored()) {
		t.Fatal("the store changed before the swap")
	}
	t2 := retentionTrust{now: at(24 * time.Hour), born: clockBorn, gate: retentionOpen}
	var want []string
	for _, grp := range mustPlan(t, eager(), t2, g.store.members).groups {
		if grp.expire {
			want = append(want, grp.keys...)
		}
	}
	if len(want) == 0 {
		t.Fatal("the fixture expires nothing")
	}
	logged := auditBytes(t, g)
	for _, key := range want {
		if !bytes.Equal(logged[key], original[key]) {
			t.Fatalf("expiring record %s is not in the audit log before the swap", key[:8])
		}
	}
	lines := bytes.Count(auditRaw(t, g), []byte("\n"))
	g.start(at(2*secondStart), eagerPolicy)
	if after := bytes.Count(auditRaw(t, g), []byte("\n")); after < lines || len(auditBytes(t, g)) != len(logged) {
		t.Fatalf("audit grew from %d to %d lines or re-logged records", lines, after)
	}
}

func TestRetainNoPathDeletesTheRunDirectoryAfterTheSwapReturns(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 35, 60))
	original := g.stored()
	var before unix.Stat_t
	if err := unix.Lstat(g.dir(), &before); err != nil {
		t.Fatal(err)
	}
	g.start(at(0), eagerPolicy)
	if !g.killAt("post-swap", 1, at(secondStart), 0) {
		t.Fatal("not killed")
	}
	dirs := runDirs(g)
	if len(dirs) != 1 {
		t.Fatalf("the run directory was deleted after the swap returned: %v", dirs)
	}
	run := g.retentionPath("mutations", dirs[0])
	old, err := os.ReadDir(filepath.Join(run, "tree"))
	if err != nil || len(old) != len(original) {
		t.Fatalf("the old tree is not intact beside the swapped store: %d of %d (%v)", len(old), len(original), err)
	}
	var now, stage unix.Stat_t
	if unix.Lstat(g.dir(), &now) != nil || unix.Lstat(filepath.Join(run, "tree"), &stage) != nil || now.Ino == before.Ino || stage.Ino != before.Ino {
		t.Fatal("mutations and the run tree were not swapped")
	}
	if _, err := os.Stat(filepath.Join(run, "plan.json")); err != nil {
		t.Fatal("plan.json is gone before S5")
	}
	// The next start finishes S5 only: the store is untouched by recovery.
	after := g.stored()
	g.start(at(2*secondStart), noPasses)
	if !equalStores(after, g.stored()) || len(runDirs(g)) != 0 {
		t.Fatal("recovery must retire the old tree and leave the store as it is")
	}
}

// ---- review findings ---------------------------------------------------

// swapRenamer performs the real exchange and then reports the error, as a call
// that fails after it took effect would.
func swapThenFail(computer, run int) error {
	if err := unix.RenameatxNp(computer, "mutations", run, "tree", unix.RENAME_SWAP); err != nil {
		return err
	}
	return unix.EIO
}

func TestRetainSwapErrorAfterTheExchangeIsReadBackByInodeAndContinues(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 40, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	result := g.start(at(secondStart), func(o *RetainOptions) { eagerPolicy(o); o.rename = swapThenFail })
	gone := keptAfter(t, g, at(24*time.Hour), retentionPolicy{groups: 1})
	if len(result.Reports) == 0 || result.Reports[0].Err != "" || len(g.stored()) != len(original)-len(gone) || len(runDirs(g)) != 0 {
		t.Fatalf("a swap that failed after taking effect was not continued: %+v", result.Reports)
	}
}

func TestRetainSwapOutcomeUnknownKeepsBothTreesFencesTheWriterAndTheNextStartResolvesIt(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 41, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	r := g.repo()
	result := <-r.Retain(context.Background(), g.options(at(secondStart), eagerPolicy, func(o *RetainOptions) {
		o.rename = swapThenFail
		o.probeFails = func() bool { return true }
	}))
	if len(result.Reports) != 1 || result.Reports[0].Err != "RETENTION_SWAP_UNKNOWN" {
		t.Fatalf("report: %+v", result.Reports)
	}
	dirs := runDirs(g)
	if len(dirs) != 1 {
		t.Fatalf("the run directory was deleted though the swap took effect: %v", dirs)
	}
	run := g.retentionPath("mutations", dirs[0])
	old, err := os.ReadDir(filepath.Join(run, "tree"))
	if err != nil || len(old) != len(original) {
		t.Fatalf("the original tree is not intact: %d of %d %v", len(old), len(original), err)
	}
	// The writer is fenced: it cannot say which tree it has pinned.
	_, _, scope, intent := processFixture()
	a, _ := r.ConnectorProcessReservation(scope)
	intent.OperationID = "after-unknown-swap"
	var failure *Failure
	if out, err := a.Reserve(context.Background(), intent); !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || (out != nil && out.Status == processsvc.Reserved) {
		t.Fatalf("the writer is not fenced as unknown: %+v %v", out, err)
	}
	_ = r.Close()
	// The next start settles it from the inodes, read-only: the stage is live, so
	// only the old tree is retired and the store is not touched.
	live := g.stored()
	g.start(at(2*secondStart), noPasses)
	if !equalStores(live, g.stored()) || len(runDirs(g)) != 0 {
		t.Fatal("recovery changed the store or left the run directory")
	}
	requireSubstore(t, g, original, g.stored(), "after an unknown swap")
}

func TestRetainSwapFailureWithTheOriginalStillLiveAbortsAndDeletesTheStageOnly(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 42, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	result := g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.passes = 1
		o.rename = func(int, int) error { return unix.EIO }
	})
	if !equalStores(original, g.stored()) || len(runDirs(g)) != 0 || len(result.Reports) != 1 || result.Reports[0].Err != "RETENTION_PASS_ABORTED" {
		t.Fatalf("%+v", result.Reports)
	}
}

func TestRetainVolumeThatClonesButCannotSwapFallsBackToTheUnlinkPath(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 43, 80))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	result := g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.rename = func(int, int) error { return unix.ENOTSUP }
	})
	if len(result.Reports) == 0 || result.Reports[0].Path != "unlink" || result.Reports[0].Err != "" || len(g.stored()) >= len(original) || len(runDirs(g)) != 0 {
		t.Fatalf("no fallback: %+v", result.Reports)
	}
}

func TestRetainWallClockBelowTheStartMarkSkipsEveryPass(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 44, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	calls := 0
	result := g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		wall := at(secondStart)
		o.now = func() time.Time {
			if calls++; calls == 1 {
				return wall
			}
			return wall.Add(-15 * day) // rolled back after the start
		}
	})
	if !equalStores(original, g.stored()) || len(result.Reports) == 0 {
		t.Fatalf("a pass ran under a rolled-back clock: %+v", result.Reports)
	}
	for _, rep := range result.Reports {
		if rep.Err != "RETENTION_CLOCK_BEHIND" {
			t.Fatalf("report %+v", rep)
		}
	}
}

func TestRetainRecordWrittenInThisLifetimeIsYoungWhateverItsMtimeSays(t *testing.T) {
	g := newRig(t, newEmptyStore(t, 45))
	g.start(at(0), eagerPolicy)
	r := g.repo()
	_, _, scope, intent := processFixture()
	var key string
	result := <-r.Retain(context.Background(), g.options(at(secondStart), eagerPolicy, func(o *RetainOptions) {
		o.fault = func(point string) {
			if point != "pass" || key != "" {
				return
			}
			// A wall clock rolled back 40 days stamps the new record's mtime.
			a, err := r.ConnectorProcessReservation(scope)
			if err != nil {
				t.Error(err)
				return
			}
			intent.OperationID = "written-under-a-rolled-back-clock"
			if out, err := a.Reserve(context.Background(), intent); err != nil || out.Status != processsvc.Reserved {
				t.Errorf("reserve: %v", err)
				return
			}
			key, _ = recordKey(processIdentity(scope, intent.OperationID))
			old := at(24 * time.Hour).Add(-40 * day)
			if err := os.Chtimes(filepath.Join(g.dir(), key), old, old); err != nil {
				t.Error(err)
			}
		}
	}))
	if key == "" {
		t.Fatalf("the hook never ran: %+v", result)
	}
	if _, ok := g.stored()[key]; !ok {
		t.Fatal("fresh replay evidence was expired by a rolled-back mtime")
	}
}

func TestRetainTamperedOrUnclaimedChunkAbortsBeforeAnyDeletion(t *testing.T) {
	for _, tc := range []string{"damaged payload", "unclaimed chunk"} {
		t.Run(tc, func(t *testing.T) {
			store := newEmptyStore(t, 46)
			for i := 0; i < 4; i++ {
				store.addAged(10*day, false, store.outputTerminal(i, 100)...)
			}
			store.addAged(20*day, false, store.settledMutation(99))
			g := newRig(t, store)
			var chunkKey string
			var chunk []byte
			for n, e := range store.entries {
				var env processOutputEnvelope
				if decodeStrict(e.raw, &env) == nil && env.Kind == "workspace_connector_process_output" {
					chunkKey, chunk = e.key, store.entries[n].raw
					break
				}
			}
			path := filepath.Join(g.dir(), chunkKey)
			switch tc {
			case "damaged payload":
				// Same length, valid envelope, wrong bytes: flip one base64 character of the data.
				i := bytes.Index(chunk, []byte(`"data":"`)) + len(`"data":"`)
				damaged := bytes.Clone(chunk)
				if damaged[i] == 'A' {
					damaged[i] = 'B'
				} else {
					damaged[i] = 'A'
				}
				if err := os.WriteFile(path, damaged, 0600); err != nil {
					t.Fatal(err)
				}
				m := store.members[0].mtime
				_ = os.Chtimes(path, m, m)
			case "unclaimed chunk":
				var env processOutputEnvelope
				_ = decodeStrict(chunk, &env)
				env.Record.Stream = "stderr"
				env.Record.Offset = 32768
				raw, err := processCanonical(env)
				if err != nil {
					t.Fatal(err)
				}
				d := processOutputDigest{Offset: env.Record.Offset, Bytes: uint32(len(env.Record.Data)), SHA256: env.Record.SHA256}
				extra := processOutputKey(env.Record.Parent, "stderr", d)
				if err := os.WriteFile(filepath.Join(g.dir(), extra), raw, 0600); err != nil {
					t.Fatal(err)
				}
				m := store.members[0].mtime
				_ = os.Chtimes(filepath.Join(g.dir(), extra), m, m)
			}
			before := g.stored()
			g.start(at(0), eagerPolicy)
			result := g.start(at(secondStart), eagerPolicy)
			if !equalStores(before, g.stored()) || len(result.Reports) == 0 || result.Reports[0].Err != "RETENTION_STORE_NOT_QUALIFIED" {
				t.Fatalf("an unqualified output group reached deletion: %+v", result.Reports)
			}
		})
	}
}

func TestRetainRetireFailureAfterTheSwapIsReported(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 47, 60))
	g.start(at(0), eagerPolicy)
	result := g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.passes = 1
		o.fault = func(point string) {
			if point == "post-swap" {
				dirs := runDirs(g)
				_ = os.WriteFile(filepath.Join(g.retentionPath("mutations", dirs[0]), "stray"), nil, 0600)
			}
		}
	})
	if len(result.Reports) != 1 || result.Reports[0].Err != "RETENTION_RETIRE_PENDING" || result.Reports[0].Groups == 0 {
		t.Fatalf("a failed retirement was reported as success: %+v", result.Reports)
	}
}

func TestRetainAStoreAboveTheListingBoundIsReportedNotTrimmed(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 48, 60))
	before := g.stored()
	g.start(at(0), eagerPolicy)
	result := g.start(at(secondStart), func(o *RetainOptions) { eagerPolicy(o); o.names = 20 })
	if !equalStores(before, g.stored()) || len(result.Reports) == 0 || result.Reports[0].Err != "RETENTION_STORE_TOO_LARGE" {
		t.Fatalf("%+v", result.Reports)
	}
}

func TestRetainCloseRacingRetainNeverLeavesAWorkerOnReleasedDescriptors(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 49, 20))
	g.start(at(0), eagerPolicy)
	for i := 0; i < 40; i++ {
		r, err := New(context.Background(), g.root)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var done <-chan RetainResult
		wg.Add(2)
		go func() { defer wg.Done(); done = r.Retain(context.Background(), g.options(at(secondStart), noPasses)) }()
		go func() { defer wg.Done(); _ = r.Close() }()
		wg.Wait()
		// Whichever won, the worker is finished or refused before Close returned.
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("a retention worker outlived Close")
		}
	}
}

func TestRetainRefusedOnceCloseHasBegunEvenBeforeItJoins(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 54, 20))
	g.start(at(0), eagerPolicy)
	r, err := New(context.Background(), g.root)
	if err != nil {
		t.Fatal(err)
	}
	var late RetainResult
	r.closeHook = func() { late = <-r.Retain(context.Background(), g.options(at(secondStart), eagerPolicy)) }
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if late.Gate == "" || len(late.Reports) != 0 {
		t.Fatalf("a Retain that arrived after Close began started a worker: %+v", late)
	}
}

func TestRetainBackupFailureNeverBlocksThePruneAndAnAbortedPlanReplacesIt(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 50, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	// A file where the backup directory belongs: every backup step fails.
	if err := os.MkdirAll(g.retentionPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(g.retentionPath("backup"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	result := g.start(at(secondStart), eagerPolicy)
	gone := keptAfter(t, g, at(24*time.Hour), retentionPolicy{groups: 1})
	passes := slices.DeleteFunc(slices.Clone(result.Reports), func(r RetainReport) bool { return r.Pass == 0 })
	if len(passes) == 0 || passes[0].Backup != "failed" || len(g.stored()) != len(original)-len(gone) {
		t.Fatalf("a broken backup blocked the prune: %+v", result.Reports)
	}
}

func TestRetainUnverifiedBackupOfAnAbortedPassIsReplacedNotAccepted(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 51, 60))
	g.start(at(0), eagerPolicy)
	// First pass aborts after the backup (a corrupt stage): the manifest is unverified.
	g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.passes = 1
		hits := 0
		o.fault = func(point string) {
			if point != "backup" {
				return
			}
			if hits++; hits == 1 {
				dirs := runDirs(g)
				tree := filepath.Join(g.retentionPath("mutations", dirs[0]), "tree")
				entries, _ := os.ReadDir(tree)
				_ = os.WriteFile(filepath.Join(tree, entries[0].Name()), []byte("{corrupt"), 0600)
			}
		}
	})
	first := readManifest(t, g)
	if first.Verified || len(first.Keys) == 0 {
		t.Fatalf("manifest of an aborted pass: %+v", first)
	}
	g.start(at(2*secondStart), eagerPolicy)
	after := readManifest(t, g)
	if !after.Verified {
		t.Fatalf("the backup was never verified: %+v", after)
	}
	for _, key := range after.Keys {
		if _, err := os.Stat(g.retentionPath("backup", "mutations", "files", key)); err != nil {
			t.Fatalf("the manifest lists %s but the backup lacks it", key[:8])
		}
	}
	if _, kept := g.stored()[after.Keys[0]]; kept {
		t.Fatal("a backed-up key is still live: the deletion did not happen")
	}
}

func TestRetainKilledInTheUnlinkPathLeavesAStoreEveryBuildAcceptsAndTheNextStartFinishes(t *testing.T) {
	const seed, groups = 52, 100
	counts := hitCounts(t, seed, groups, 1)
	for _, point := range []string{"pre-unlink", "unlink", "backup", "audit"} {
		if counts[point] == 0 {
			t.Fatalf("the unlink path never reached %q: %v", point, counts)
		}
	}
	for _, point := range []string{"pre-unlink", "unlink"} {
		for _, nth := range slices.Compact([]int{1, (counts[point] + 1) / 2, counts[point]}) {
			t.Run(fmt.Sprintf("%s#%d", point, nth), func(t *testing.T) {
				g := newRig(t, newRetentionStore(t, seed, groups))
				original := g.stored()
				g.start(at(0), eagerPolicy)
				if !g.killAt(point, nth, at(secondStart), 1) {
					t.Fatal("not killed")
				}
				requireSubstore(t, g, original, g.stored(), "killed in the unlink path")
				// Reopen on this build: the unlink path again, to the same end.
				g.start(at(2*secondStart), func(o *RetainOptions) { eagerPolicy(o); o.capacity = 1 })
				requireSubstore(t, g, original, g.stored(), "next start")
				if len(g.stored()) >= len(original) {
					t.Fatal("the next start pruned nothing")
				}
			})
		}
	}
}

func TestRetainAuditNeverHoldsTheSameEntryTwiceAcrossAKillAndARetry(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 53, 80))
	g.start(at(0), eagerPolicy)
	for _, point := range []string{"audit-written", "verified"} {
		if !g.killAt(point, 1, at(secondStart), 0) {
			t.Fatalf("not killed at %s", point)
		}
	}
	g.start(at(2*secondStart), eagerPolicy)
	seen := map[string]int{}
	for _, line := range bytes.Split(bytes.TrimSpace(auditRaw(t, g)), []byte("\n")) {
		var e auditEntry
		if err := json.Unmarshal(line, &e); err != nil || !verifyAuditEntry(e) {
			t.Fatalf("a line of the audit log is not a verified entry: %v", err)
		}
		seen[e.ID]++
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("entry %s appears on %d lines", id[:8], n)
		}
	}
}

// ---- second review ----------------------------------------------------

func TestRetainRollbackSeenInOneLifetimeIsRememberedAcrossLaunches(t *testing.T) {
	store := newEmptyStore(t, 60)
	for i := 0; i < 3; i++ {
		store.addAged(day, false, store.outputTerminal(i, 100)...)
	}
	g := newRig(t, store)
	g.start(at(0), eagerPolicy)
	g.start(at(secondStart), eagerPolicy)
	// A lifetime whose wall clock is rolled back 40 days after it started: the
	// pass sees it and writes the window; Shell operations completed while it was
	// behind carry mtimes from the rolled-back clock.
	third := at(2 * secondStart)
	calls := 0
	g.start(third, func(o *RetainOptions) {
		eagerPolicy(o)
		o.now = func() time.Time {
			if calls++; calls == 1 {
				return third
			}
			return third.Add(-40 * day)
		}
	})
	stamp := third.Add(-40 * day).Add(time.Minute)
	for key := range g.stored() {
		if err := os.Chtimes(filepath.Join(g.dir(), key), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	original := g.stored()
	// The clock is restored; every later start is honest and a day apart.
	survived := 0
	for k := 0; k < 14; k++ {
		g.start(third.Add(time.Hour+time.Duration(k)*secondStart), eagerPolicy)
		if len(g.stored()) < len(original) {
			break
		}
		survived++
	}
	// Trusted time moves at most a day per start: seven days of it is at least
	// seven starts after the gate reopened, not the first start after the restore.
	if survived < 7 {
		t.Fatalf("operations written under a rolled-back clock were pruned after %d starts", survived)
	}
	if len(g.stored()) >= len(original) {
		t.Fatal("the records never aged out: the rollback window must expire")
	}
}

func TestRetainClockStateRemembersTheRollbackWindowStrictly(t *testing.T) {
	state, _ := clockStart(t, nil, clockOrigin)
	state, _ = clockStart(t, state, clockOrigin.Add(25*time.Hour))
	behind := rolledBack(*state, clockOrigin.Add(25*time.Hour).Add(-40*day))
	if behind.Open || behind.Floor.IsZero() || !behind.Mark.Equal(state.Wall) || !behind.valid() {
		t.Fatalf("rolled back state: %+v", behind)
	}
	raw, err := encodeRetentionClock(behind)
	if err != nil || decodeRetentionClock(raw) == nil {
		t.Fatalf("not canonical: %v", err)
	}
	// An older clock.json without the fields is treated as absent.
	legacy := []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T09:00:00Z","first":"2026-12-01T09:00:00Z","open":true}` + "\n")
	if decodeRetentionClock(legacy) != nil {
		t.Fatal("a state without the rollback fields was accepted")
	}
	_, trust := clockStart(t, &behind, clockOrigin.Add(26*time.Hour))
	if trust.reopen.IsZero() || trust.floor.IsZero() {
		t.Fatalf("restore did not reopen the window: %+v", trust)
	}
	mtime := behind.Floor.Add(time.Minute)
	if age := trust.age(mtime); age > time.Hour {
		t.Fatalf("a record stamped inside the window looks %v old", age)
	}
	if age := trust.age(behind.Floor.Add(-time.Hour)); age < 30*day {
		t.Fatalf("a record from before the window is younger than it is: %v", age)
	}
}

func TestRetainSurvivorChangedInTheStageIsNeverSwappedInEvenIfItQualifies(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 61, 80))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	changed := false
	result := g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.passes = 1
		o.fault = func(point string) {
			if point != "backup" || changed {
				return
			}
			dirs := runDirs(g)
			tree := filepath.Join(g.retentionPath("mutations", dirs[0]), "tree")
			entries, _ := os.ReadDir(tree)
			want := []byte(strings.Repeat("b", 64))
			for _, e := range entries {
				path := filepath.Join(tree, e.Name())
				raw, _ := os.ReadFile(path)
				if !bytes.Contains(raw, want) {
					continue
				}
				// One hex digit of a receipt digest: still canonical, still the same record.
				flipped := bytes.Replace(raw, want, []byte("c"+strings.Repeat("b", 63)), 1)
				if _, err := qualifyProcessHistoryBoundedContext(context.Background(), []settledBytes{{key: e.Name(), raw: flipped}}, g.selection, 1); err != nil {
					continue
				}
				if err := os.WriteFile(path, flipped, 0600); err != nil {
					t.Error(err)
					return
				}
				changed = true
				return
			}
		}
	})
	if !changed {
		t.Skip("no qualifier-valid record to alter in this fixture")
	}
	if !equalStores(original, g.stored()) || len(result.Reports) == 0 || result.Reports[0].Err != "RETENTION_PASS_ABORTED" {
		t.Fatalf("a changed survivor was swapped in: %+v", result.Reports)
	}
}

func replaceLast(s, old, new string) string {
	i := strings.LastIndex(s, old)
	return s[:i] + new + s[i+len(old):]
}

func TestAuditDamagedDigestOnlyEntryIsNotEvidence(t *testing.T) {
	line := fakeLine(t, 7, 200, clockOrigin)
	short := string(line.short)
	member := line.entry.Group[0]
	damage := map[string]string{
		"digest": strings.Replace(short, member.SHA256, strings.Repeat("a", 64), 1),
		"key":    strings.Replace(short, member.Key, strings.Repeat("a", 64)+".json", 1),
		"size":   strings.Replace(short, `"size":200`, `"size":201`, 1),
		"mtime":  replaceLast(short, clockOrigin.UTC().Format(time.RFC3339Nano), clockOrigin.Add(time.Hour).UTC().Format(time.RFC3339Nano)),
	}
	for name, bad := range damage {
		t.Run(name, func(t *testing.T) {
			if bad == short {
				t.Fatal("fixture")
			}
			p, base := auditRetainer(t)
			if err := os.Mkdir(filepath.Join(base, "audit"), 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(base, "audit", auditCurrent)
			if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
				t.Fatal(err)
			}
			if err := p.auditAppend(sliceLines([]auditLine{line})); err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(path)
			if !bytes.HasSuffix(raw, line.full) {
				t.Fatalf("a damaged digest-only entry suppressed the replacement (%s)", name)
			}
		})
	}
	// An intact digest-only entry is evidence: nothing is appended again.
	p, base := auditRetainer(t)
	if err := os.Mkdir(filepath.Join(base, "audit"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "audit", auditCurrent)
	if err := os.WriteFile(path, line.short, 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.auditAppend(sliceLines([]auditLine{line})); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); !bytes.Equal(raw, line.short) {
		t.Fatal("an intact digest-only entry was not accepted as evidence")
	}
}

func TestRetainUnlinkFailureMidBatchIsCountedExactly(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 62, 100))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	var locked string
	result := g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.passes = 1
		o.capacity = 1
		o.fault = func(point string) {
			if point != "pre-unlink" || locked != "" {
				return
			}
			gone := keptAfter(t, g, at(24*time.Hour), retentionPolicy{groups: 1})
			var keys []string
			for k := range gone {
				if kind, ok := retainKindOf(g.store, indexOf(g.store, k)); ok && !kind.swapOnly() {
					keys = append(keys, k)
				}
			}
			slices.Sort(keys)
			// An immutable file cannot be unlinked: a batch fails part way.
			locked = keys[len(keys)/2]
			if err := unix.Chflags(filepath.Join(g.dir(), locked), unix.UF_IMMUTABLE); err != nil {
				t.Error(err)
			}
		}
	})
	t.Cleanup(func() { _ = unix.Chflags(filepath.Join(g.dir(), locked), 0) })
	after := g.stored()
	removed := len(original) - len(after)
	records := 0
	for _, rep := range result.Reports {
		records += rep.Records
	}
	if removed == 0 || records != removed {
		t.Fatalf("reported %d records removed, %d actually left: %+v", records, removed, result.Reports)
	}
}

func indexOf(s *retentionStore, key string) int {
	for n, e := range s.entries {
		if e.key == key {
			return n
		}
	}
	return -1
}

func TestRetainFallbackFromSwapCountsExpiredGroupsOnceAndReportsActualWork(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 63, 80))
	g.start(at(0), eagerPolicy)
	var diag bytes.Buffer
	result := g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.rename = func(int, int) error { return unix.ENOTSUP }
		o.Diagnostics = &diag
	})
	t2 := retentionTrust{now: at(24 * time.Hour), born: clockBorn, gate: retentionOpen}
	plan := mustPlan(t, eager(), t2, g.store.members)
	var swapOnly, expiring int
	for _, grp := range plan.groups {
		held := false
		for _, k := range grp.keys {
			if kind, ok := retainKindOf(g.store, indexOf(g.store, k)); ok && kind.swapOnly() {
				held = true
			}
		}
		if grp.expire && !held {
			expiring++
		}
		if held {
			swapOnly++
		}
	}
	got := 0
	for _, rep := range result.Reports {
		got += rep.Expired
	}
	if got != expiring {
		t.Fatalf("expired groups reported %d times, %d actually removed on the unlink path", got, expiring)
	}
	if !strings.Contains(diag.String(), "retention: pass=1 path=unlink") || strings.Contains(diag.String(), "/") && strings.Contains(diag.String(), g.state) {
		t.Fatalf("diagnostics: %q", diag.String())
	}
}

func TestRetainWindowBudgetIsEnforcedOnBothPaths(t *testing.T) {
	for _, tc := range []struct {
		name     string
		capacity int
	}{{"swap", 0}, {"unlink", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t, newRetentionStore(t, 64, 80))
			original := g.stored()
			g.start(at(0), eagerPolicy)
			result := g.start(at(secondStart), func(o *RetainOptions) {
				eagerPolicy(o)
				o.passes = 1
				o.capacity = tc.capacity
				o.window = time.Nanosecond
			})
			if !equalStores(original, g.stored()) || len(runDirs(g)) != 0 {
				t.Fatalf("a window over budget still changed the store: %+v", result.Reports)
			}
			if len(result.Reports) != 1 || result.Reports[0].Err != "RETENTION_PASS_ABORTED" || result.Reports[0].Expired != 0 || result.Reports[0].Groups != 0 || result.Reports[0].Records != 0 || result.Reports[0].PlannedGroups == 0 {
				t.Fatalf("an aborted pass must report planned work only: %+v", result.Reports)
			}
		})
	}
}

func TestRetainUnlinkFallbackPrunesEveryEligibleSettledGroupBelowTheTrigger(t *testing.T) {
	store := newEmptyStore(t, 65)
	for i := 0; i < 255; i++ {
		store.addAged(8*day, false, store.settledMutation(i))
	}
	store.addAged(8*day, false, store.outputTerminal(1000, 100)...)
	g := newRig(t, store)
	g.start(at(0), func(*RetainOptions) {})
	result := g.start(at(secondStart), func(o *RetainOptions) { o.noClone = true })
	after := g.stored()
	outputKeys := 0
	for n, e := range store.entries {
		if kind, ok := retainKindOf(store, n); ok && kind.swapOnly() {
			outputKeys++
			if after[e.key] == nil {
				t.Fatal("an output record was unlinked")
			}
		}
	}
	if len(after) != outputKeys {
		t.Fatalf("%d records remain, want only the %d of the output group: %+v", len(after), outputKeys, result.Reports)
	}
	if len(result.Reports) == 0 || result.Reports[0].Held != 1 || result.Reports[0].Err == "RETENTION_OUTPUT_GROUPS_HELD" {
		t.Fatalf("report: %+v", result.Reports)
	}
}

func TestRetainAuditFailureHoldsOnlyTheExpiringGroups(t *testing.T) {
	for _, path := range []string{"swap", "unlink"} {
		t.Run(path, func(t *testing.T) {
			g := newRig(t, newRetentionStore(t, 66, 80))
			original := g.stored()
			g.start(at(0), eagerPolicy)
			// A file where the audit directory belongs: the log cannot be opened.
			if err := os.MkdirAll(g.retentionPath(), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(g.retentionPath("audit"), []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
			result := g.start(at(secondStart), func(o *RetainOptions) {
				eagerPolicy(o)
				o.passes = 1
				if path == "unlink" {
					o.capacity = 1
				}
			})
			t2 := retentionTrust{now: at(24 * time.Hour), born: clockBorn, gate: retentionOpen}
			plan := mustPlan(t, eager(), t2, g.store.members)
			after := g.stored()
			for _, grp := range plan.groups {
				for _, k := range grp.keys {
					_, kept := after[k]
					if grp.expire && !kept {
						t.Fatalf("an expiring group was deleted without an audit entry")
					}
				}
			}
			if len(after) >= len(original) {
				t.Fatalf("settled groups were blocked by the audit failure: %+v", result.Reports)
			}
			failed := false
			for _, rep := range result.Reports {
				failed = failed || rep.Err == "RETENTION_AUDIT_UNAVAILABLE"
			}
			if !failed {
				t.Fatalf("the audit failure is not reported: %+v", result.Reports)
			}
		})
	}
}

func TestRetainQuarantineCustodyStartsWhenTheRunEntersIt(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 67, 30))
	g.start(at(0), eagerPolicy)
	old := at(secondStart).Add(-40 * day)
	for _, name := range []string{"run-aaaaaaaaaaaa", "run-bbbbbbbbbbbb"} {
		dir := g.retentionPath("mutations", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plan.json"), []byte("garbage"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	g.start(at(secondStart), noPasses)
	held, _ := os.ReadDir(g.retentionPath("quarantine"))
	if len(held) != 1 || held[0].Name() != "run-aaaaaaaaaaaa" {
		t.Fatalf("the first run was not kept in custody: %v", held)
	}
	if _, err := os.Stat(g.retentionPath("mutations", "run-bbbbbbbbbbbb")); err != nil {
		t.Fatal("the second run was settled although the slot was occupied")
	}
}

func TestRetainUnreadableAuditLogDoesNotBlockAPassWithNoExpiry(t *testing.T) {
	store := newEmptyStore(t, 68)
	for i := 0; i < 40; i++ {
		store.addAged(9*day, false, store.settledMutation(i))
	}
	g := newRig(t, store)
	g.start(at(0), eagerPolicy)
	if err := os.MkdirAll(g.retentionPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(g.retentionPath("audit"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	result := g.start(at(secondStart), eagerPolicy)
	// Housekeeping may report the unreadable log; the pass itself must not care.
	passes := slices.DeleteFunc(slices.Clone(result.Reports), func(r RetainReport) bool { return r.Pass == 0 })
	if len(g.stored()) != 0 || len(passes) == 0 || passes[0].Err != "" {
		t.Fatalf("an unreadable audit log blocked a settled-only pass: %+v", result.Reports)
	}
}

var _ = sync.Mutex{}
