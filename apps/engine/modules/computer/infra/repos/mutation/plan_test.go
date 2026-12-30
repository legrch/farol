package mutation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

const day = 24 * time.Hour

// openTrust is a start with trusted time at clockOrigin, a profile that is far
// older than every fixture and a gate that allows pruning.
func openTrust() retentionTrust {
	return retentionTrust{now: clockOrigin, born: clockOrigin.Add(-365 * day), gate: retentionOpen}
}

// aged is a member whose newest mtime is the given age before trusted now.
func aged(key string, age time.Duration, size int64, protected bool, links ...string) retentionMember {
	return retentionMember{key: key, size: size, mtime: clockOrigin.Add(-age), protected: protected, links: links}
}

// eager makes every prunable group start a pass, so a test sees the selection.
func eager() retentionPolicy { return retentionPolicy{groups: 1} }

func planKeys(p retentionPlan) [][]string {
	var out [][]string
	for _, g := range p.groups {
		out = append(out, g.keys)
	}
	return out
}

func mustPlan(t *testing.T, policy retentionPolicy, trust retentionTrust, members []retentionMember) retentionPlan {
	t.Helper()
	p, err := planRetention(policy, trust, members)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRetentionPlanKeepsSixDaysAndPrunesEightDays(t *testing.T) {
	members := []retentionMember{
		aged("six", 6*day, 10, false),
		aged("eight", 8*day, 10, false),
		aged("seven-less", 7*day-time.Nanosecond, 10, false),
		aged("seven-and", 7*day+time.Nanosecond, 10, false),
		aged("young", time.Hour, 10, false),
	}
	p := mustPlan(t, eager(), openTrust(), members)
	if got := planKeys(p); !reflect.DeepEqual(got, [][]string{{"eight"}, {"seven-and"}}) {
		t.Fatalf("selected %v", got)
	}
	if p.groups[0].expire || p.prunable != 2 || p.prunableBytes != 20 || p.names != 5 || p.bytes != 50 {
		t.Fatalf("counts: %+v", p)
	}
}

func TestRetentionPlanKeepsTwentyNineDaysAndExpiresThirtyOneDays(t *testing.T) {
	members := []retentionMember{
		aged("unknown-29", 29*day, 10, true),
		aged("unknown-31", 31*day, 10, true),
		aged("unknown-30", 30*day, 10, true),
		aged("unknown-30-less", 30*day-time.Nanosecond, 10, true),
		aged("unknown-8", 8*day, 10, true),
		aged("settled-31", 31*day, 10, false),
	}
	p := mustPlan(t, eager(), openTrust(), members)
	if got := planKeys(p); !reflect.DeepEqual(got, [][]string{{"settled-31"}, {"unknown-31"}, {"unknown-30"}}) {
		t.Fatalf("selected %v", got)
	}
	for _, g := range p.groups {
		if g.expire != strings.HasPrefix(g.keys[0], "unknown") {
			t.Fatalf("%v: expire=%v, only a protected group needs its audit copy", g.keys, g.expire)
		}
	}
}

func TestRetentionPlanOneProtectedMemberProtectsTheGroupAndNewestMtimeDecidesAge(t *testing.T) {
	members := []retentionMember{
		aged("terminal", 20*day, 10, true, "chunk"),
		aged("chunk", 20*day, 10, false),
		aged("old", 20*day, 10, false, "new"),
		aged("new", 2*day, 10, false),
		aged("lone", 20*day, 10, false),
	}
	p := mustPlan(t, eager(), openTrust(), members)
	if got := planKeys(p); !reflect.DeepEqual(got, [][]string{{"lone"}}) {
		t.Fatalf("a protected or recently written group was selected: %v", got)
	}
	members[0].mtime = clockOrigin.Add(-31 * day)
	members[1].mtime = clockOrigin.Add(-45 * day)
	p = mustPlan(t, eager(), openTrust(), members)
	if got := planKeys(p); !reflect.DeepEqual(got, [][]string{{"chunk", "terminal"}, {"lone"}}) || !p.groups[0].expire || p.groups[0].age != 31*day {
		t.Fatalf("an expired group was not taken whole: %v %+v", got, p.groups)
	}
}

func TestRetentionPlanClampedMtimesAreKept(t *testing.T) {
	trust := retentionTrust{now: clockOrigin, born: clockOrigin.Add(-100 * day)}
	members := []retentionMember{
		aged("before-profile", 400*day, 10, false),
		{key: "future", size: 10, mtime: clockOrigin.Add(day)},
		{key: "zero", size: 10},
		aged("real", 50*day, 10, false),
		aged("group-old", 50*day, 10, false, "group-future"),
		{key: "group-future", size: 10, mtime: clockOrigin.Add(30 * day)},
		aged("unknown-before-profile", 400*day, 10, true),
	}
	p := mustPlan(t, eager(), trust, members)
	if got := planKeys(p); !reflect.DeepEqual(got, [][]string{{"real"}}) {
		t.Fatalf("a clamped record was selected: %v", got)
	}
}

func TestRetentionPlanClosedGateDeletesNothing(t *testing.T) {
	members := []retentionMember{aged("settled", 90*day, 10, false), aged("unknown", 90*day, 10, true)}
	for _, gate := range []retentionGate{retentionFirst, retentionBehind, retentionBirth} {
		trust := openTrust()
		trust.gate = gate
		p := mustPlan(t, eager(), trust, members)
		if p.pass || len(p.groups) != 0 || p.prunable != 0 || p.prunableBytes != 0 || p.gate != gate || p.names != 2 {
			t.Fatalf("gate %d allowed work: %+v", gate, p)
		}
	}
	if p := mustPlan(t, eager(), openTrust(), members); !p.pass || len(p.groups) != 2 {
		t.Fatalf("the open gate did not plan: %+v", p)
	}
}

func TestRetentionPlanWeakPolicyCannotShortenTheFloors(t *testing.T) {
	members := []retentionMember{
		aged("six", 6*day, 10, false),
		aged("unknown-29", 29*day, 10, true),
		aged("eight", 8*day, 10, false),
	}
	weak := retentionPolicy{settled: time.Second, unknown: time.Minute, overdue: time.Second, groups: 1, bytes: 1, batch: 99}
	if got := planKeys(mustPlan(t, weak, openTrust(), members)); !reflect.DeepEqual(got, [][]string{{"eight"}}) {
		t.Fatalf("a weak policy deleted inside the floor: %v", got)
	}
}

func TestRetentionPlanTriggers(t *testing.T) {
	many := func(n int, age time.Duration, size int64) []retentionMember {
		out := make([]retentionMember, n)
		for i := range out {
			out[i] = aged(fmt.Sprintf("k%04d", i), age, size, false)
		}
		return out
	}
	protectedMany := func(n int, age time.Duration, size int64) []retentionMember {
		out := many(n, age, size)
		for i := range out {
			out[i].protected = true
		}
		return out
	}
	for name, tc := range map[string]struct {
		members []retentionMember
		pass    bool
	}{
		"255 groups":                   {many(255, 8*day, 1), false},
		"256 groups":                   {many(256, 8*day, 1), true},
		"one group below 4 MiB":        {many(1, 8*day, 4<<20-1), false},
		"one group at 4 MiB":           {many(1, 8*day, 4<<20), true},
		"a group at 14 days":           {many(1, 14*day, 1), false},
		"a group past 14 days":         {many(1, 14*day+time.Nanosecond, 1), true},
		"an expired group":             {[]retentionMember{aged("u", 30*day, 1, true)}, true},
		"nothing prunable":             {many(300, 6*day, 1<<20), false},
		"protected groups are idle":    {protectedMany(300, 29*day, 1<<20), false},
		"nine prunable plus overdue":   {append(many(9, 8*day, 1), aged("old", 15*day, 1, false)), true},
		"prunable bytes sum properly":  {[]retentionMember{aged("a", 8*day, 2<<20, false), aged("b", 9*day, 2<<20, false)}, true},
		"prunable bytes below the sum": {[]retentionMember{aged("a", 8*day, 2<<20, false), aged("b", 9*day, 2<<20-1, false)}, false},
	} {
		p := mustPlan(t, retentionPolicy{}, openTrust(), tc.members)
		if p.pass != tc.pass || (len(p.groups) > 0) != tc.pass {
			t.Fatalf("%s: pass=%v groups=%d", name, p.pass, len(p.groups))
		}
		if !tc.pass && p.prunable > 0 && len(p.groups) != 0 {
			t.Fatalf("%s: groups selected without a trigger", name)
		}
	}
}

func TestRetentionPlanBatchTakesTheOldestGroupsFirst(t *testing.T) {
	members := []retentionMember{
		aged("c", 10*day, 1, false),
		aged("a", 10*day, 1, false),
		aged("oldest", 40*day, 1, false),
		aged("b", 12*day, 1, false),
		aged("not-yet", 7*day, 1, false),
	}
	p := mustPlan(t, retentionPolicy{groups: 1, batch: 3}, openTrust(), members)
	if got := planKeys(p); !reflect.DeepEqual(got, [][]string{{"oldest"}, {"b"}, {"a"}}) || p.prunable != 4 {
		t.Fatalf("batch %v prunable %d", got, p.prunable)
	}
}

func TestRetentionPlanBatchNeverExceedsFiveHundredTwelve(t *testing.T) {
	members := make([]retentionMember, 1300)
	for i := range members {
		members[i] = aged(fmt.Sprintf("g%05d", i), 9*day, 1, false)
	}
	for _, batch := range []int{0, 512, 513, 1 << 20} {
		p := mustPlan(t, retentionPolicy{groups: 1, batch: batch}, openTrust(), members)
		if len(p.groups) != 512 || p.prunable != 1300 {
			t.Fatalf("batch %d selected %d of %d", batch, len(p.groups), p.prunable)
		}
	}
}

func TestRetentionPlanAbortsOnAnythingThatIsNotAClosedRecordSet(t *testing.T) {
	base := func() []retentionMember {
		return []retentionMember{aged("a", 10*day, 1, false, "b"), aged("b", 10*day, 1, false)}
	}
	for name, change := range map[string]func([]retentionMember) []retentionMember{
		"foreign":   func(m []retentionMember) []retentionMember { m[1].foreign = true; return m },
		"dangling":  func(m []retentionMember) []retentionMember { m[0].links = []string{"missing"}; return m },
		"duplicate": func(m []retentionMember) []retentionMember { m[1].key = "a"; return m },
		"empty":     func(m []retentionMember) []retentionMember { m[1].key = ""; return m },
		"negative":  func(m []retentionMember) []retentionMember { m[1].size = -1; return m },
		"stray-only": func(m []retentionMember) []retentionMember {
			return append(m, retentionMember{key: ".k.tmp-1", foreign: true})
		},
	} {
		for _, gate := range []retentionGate{retentionOpen, retentionFirst} {
			trust := openTrust()
			trust.gate = gate
			p, err := planRetention(eager(), trust, change(base()))
			if !errors.Is(err, errRetentionStore) || p.pass || len(p.groups) != 0 {
				t.Fatalf("%s gate %d: %+v %v", name, gate, p, err)
			}
		}
	}
	if p := mustPlan(t, eager(), openTrust(), base()); len(p.groups) != 1 || len(p.groups[0].keys) != 2 {
		t.Fatalf("the valid control was not planned whole: %+v", p)
	}
}

func TestRetentionPlanSizeWallsOnlyFlagUnknown(t *testing.T) {
	young := func(n int, size int64) []retentionMember {
		out := make([]retentionMember, n)
		for i := range out {
			out[i] = aged(fmt.Sprintf("y%05d", i), time.Hour, size, false)
		}
		return out
	}
	for name, tc := range map[string]struct {
		members []retentionMember
		unknown bool
	}{
		"4096 names":      {young(4096, 1), false},
		"4097 names":      {young(4097, 1), true},
		"64 MiB":          {young(4, 16<<20), false},
		"64 MiB and more": {young(4, 16<<20+1), true},
	} {
		p := mustPlan(t, eager(), openTrust(), tc.members)
		if p.unknown != tc.unknown || p.pass || len(p.groups) != 0 || p.prunable != 0 {
			t.Fatalf("%s: young records beyond the walls were touched or not flagged: %+v", name, p)
		}
	}
	// Unknown follows what the plan really removes: nothing when no pass starts,
	// and only one batch when more is prunable than a pass may take.
	old := func(n int) []retentionMember {
		out := make([]retentionMember, n)
		for i := range out {
			out[i] = aged(fmt.Sprintf("o%05d", i), 9*day, 1, false)
		}
		return out
	}
	if p := mustPlan(t, retentionPolicy{}, openTrust(), append(young(4000, 1), old(200)...)); p.pass || !p.unknown || p.prunable != 200 {
		t.Fatalf("a pass that did not start was counted as removing groups: %+v", p)
	}
	if p := mustPlan(t, retentionPolicy{groups: 1, batch: 100}, openTrust(), append(young(4000, 1), old(200)...)); !p.pass || len(p.groups) != 100 || !p.unknown {
		t.Fatalf("groups left for a later pass were counted as removed: %+v", p)
	}
	// Prunable groups leave first: a store over the wall only by old groups is
	// not unknown once the plan removes them.
	members := append(young(4000, 1), func() []retentionMember {
		out := make([]retentionMember, 200)
		for i := range out {
			out[i] = aged(fmt.Sprintf("o%05d", i), 9*day, 1, false)
		}
		return out
	}()...)
	if p := mustPlan(t, eager(), openTrust(), members); p.unknown || p.prunable != 200 {
		t.Fatalf("old groups counted toward unknown: %+v", p)
	}
}

func TestRetentionPlanIsIndependentOfListingOrder(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	var members []retentionMember
	for i := 0; i < 60; i++ {
		var links []string
		if i%3 == 1 {
			links = []string{fmt.Sprintf("m%02d", i-1)}
		}
		members = append(members, aged(fmt.Sprintf("m%02d", i), time.Duration(rng.IntN(45*24))*time.Hour, int64(1+i), i%7 == 0, links...))
	}
	want := mustPlan(t, retentionPolicy{groups: 1, batch: 11}, openTrust(), members)
	for n := 0; n < 20; n++ {
		shuffled := slices.Clone(members)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if got := mustPlan(t, retentionPolicy{groups: 1, batch: 11}, openTrust(), shuffled); !reflect.DeepEqual(got, want) {
			t.Fatalf("the plan depends on listing order:\n%+v\n%+v", got, want)
		}
	}
}

// An existing profile whose clock jumped forward at one start deletes and
// expires nothing: trusted time moved by a day, so every record stays inside
// the floor, while a plain wall clock would have pruned and expired them.
func TestRetentionForwardJumpAtOneStartDeletesAndExpiresNothing(t *testing.T) {
	for _, jump := range []time.Duration{7 * day, 40 * day} {
		born := clockOrigin.Add(-100 * day)
		state, _ := advanceRetentionClock(nil, clockOrigin, born)
		state, trust := advanceRetentionClock(&state, clockOrigin.Add(day), born)
		if trust.gate != retentionOpen {
			t.Fatalf("setup: the gate is %d", trust.gate)
		}
		// Last written at the second start, an UNKNOWN write 25 days old, a
		// group written 5 days before the first start and a fresh one.
		start := clockOrigin.Add(day)
		store := []retentionMember{
			{key: "fresh", size: 10, mtime: start},
			{key: "week", size: 10, mtime: clockOrigin.Add(-5 * day)},
			{key: "unknown", size: 10, mtime: clockOrigin.Add(-25 * day), protected: true},
			{key: "unknown-fresh", size: 10, mtime: start, protected: true},
		}
		wall := start.Add(jump)
		jumped, trust := advanceRetentionClock(&state, wall, born)
		if trust.gate != retentionOpen || trust.now.Sub(start) != day {
			t.Fatalf("jump %v: trusted time moved by %v", jump, trust.now.Sub(start))
		}
		plan := mustPlan(t, eager(), trust, store)
		if plan.pass || len(plan.groups) != 0 || plan.prunable != 0 {
			t.Fatalf("jump %v deleted or expired %+v", jump, plan.groups)
		}
		// The control: the same store judged by the jumped wall clock loses
		// the settled week and expires the UNKNOWN write.
		naive := retentionTrust{now: wall, born: born, gate: retentionOpen}
		if p := mustPlan(t, eager(), naive, store); p.prunable < 2 {
			t.Fatalf("jump %v: the control does not show the hazard: %+v", jump, p)
		}
		// Ages then catch up one day per start, never at once.
		next := jumped
		var seen []int
		for n := 1; n <= 40; n++ {
			next, trust = advanceRetentionClock(&next, wall.Add(time.Duration(n)*day), born)
			plan := mustPlan(t, eager(), trust, store)
			if n == 1 && (len(plan.groups) != 1 || plan.groups[0].keys[0] != "week") {
				t.Fatalf("jump %v: the first catch-up pass must take exactly the settled week: %+v", jump, plan.groups)
			}
			seen = append(seen, plan.prunable)
		}
		if seen[0] != 1 || !slices.Contains(seen, 1) || seen[len(seen)-1] < 2 || !slices.IsSorted(seen) {
			t.Fatalf("jump %v: catch-up is not gradual: %v", jump, seen)
		}
	}
}

// ---------------------------------------------------------------------------
// The property test: whatever a plan deletes, the unchanged fresh qualifier
// still accepts what is left. Records are real encodings of every group kind.

type retentionTruth struct {
	keys      []string
	protected bool
	age       time.Duration
}

type retentionStore struct {
	t         *testing.T
	rng       *rand.Rand
	selection SettledSelection
	entries   []settledBytes
	members   []retentionMember
	groups    []retentionTruth
	n         int
}

type retentionRecord struct {
	key   string
	raw   []byte
	links []string
}

func (s *retentionStore) uuid() string {
	s.n++
	return fmt.Sprintf("00000000-0000-4000-8000-%012x", s.n)
}

func (s *retentionStore) must(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *retentionStore) age() time.Duration {
	if s.rng.IntN(3) == 0 {
		return time.Duration(s.rng.Int64N(int64(60 * day)))
	}
	edges := []time.Duration{0, time.Hour, 3 * day, 7*day - time.Minute, 7*day + time.Minute, 9 * day, 14*day - time.Minute, 14*day + time.Minute, 20 * day, 30*day - time.Minute, 30*day + time.Minute, 45 * day, 60 * day}
	return edges[s.rng.IntN(len(edges))]
}

// group stores one group. Its newest member is exactly age old; the others are
// the same age or older, so the group's age is known without the planner.
func (s *retentionStore) group(protected bool, records ...retentionRecord) {
	age := s.age()
	newest := s.rng.IntN(len(records))
	truth := retentionTruth{protected: protected, age: age}
	for n, r := range records {
		mtime := age
		if n != newest {
			mtime += time.Duration(s.rng.Int64N(int64(10 * day)))
		}
		s.entries = append(s.entries, settledBytes{key: r.key, raw: bytes.Clone(r.raw)})
		s.members = append(s.members, retentionMember{key: r.key, size: int64(len(r.raw)), mtime: clockOrigin.Add(-mtime), protected: protected, links: r.links})
		truth.keys = append(truth.keys, r.key)
	}
	slices.Sort(truth.keys)
	s.groups = append(s.groups, truth)
}

func (s *retentionStore) process() {
	_, _, scope, intent := processFixture()
	intent.OperationID = fmt.Sprintf("operation-%d", s.n)
	s.n++
	switch s.rng.IntN(3) {
	case 0: // a v4 intent: always protected
		intent.Seal.Write = s.rng.IntN(2) == 0
		raw, err := encodeProcess(scope, intent)
		s.must(err)
		key, err := recordKey(processIdentity(scope, intent.OperationID))
		s.must(err)
		s.group(true, retentionRecord{key: key, raw: raw})
	default: // a terminal with output chunks
		sizes := []int{0, 100, 40000, 70000}
		value := terminalValue(bytes.Repeat([]byte{byte(s.n)}, sizes[s.rng.IntN(len(sizes))]), bytes.Repeat([]byte{byte(s.n + 1)}, sizes[s.rng.IntN(len(sizes))]))
		value.Intent.OperationID = intent.OperationID
		value.Intent.Seal.Write = s.rng.IntN(2) == 0
		unconfirmed := value.Intent.Seal.Write && s.rng.IntN(2) == 0
		if unconfirmed {
			value.Observation.Supervisor = processdomain.SupervisorExited
			value.Observation.GroupCleanup, value.Observation.DescendantCleanup = processdomain.CleanupUnverified, processdomain.CleanupUnverified
		}
		raw, chunks, err := encodeProcessTerminal(value)
		s.must(err)
		key, err := recordKey(processIdentity(value.Scope, value.Intent.OperationID))
		s.must(err)
		records := []retentionRecord{{key: key, raw: raw}}
		for _, chunk := range chunks {
			records = append(records, retentionRecord{key: chunk.key, raw: chunk.raw, links: []string{key}})
		}
		s.group(unconfirmed, records...)
	}
}

func (s *retentionStore) scratch(run string, completed bool) (*domain.State, string, []byte) {
	_, _, owner := ownerFixture(s.t)
	b := owner.Binding()
	b.Identity.OperationID = run
	b.RelativePath = domain.ScratchPath(run)
	b.Scratch = domain.ScratchBinding{RunID: run, Root: "/work", RootIdentity: domain.DirectoryIdentity{Device: "7", Inode: "2"}, Leaf: b.RelativePath, ExpectedInventory: domain.EmptyScratchInventory}
	state, err := domain.NewPrepared(b)
	s.must(err)
	if completed {
		state, err = state.Complete(domain.Receipt{Operation: domain.ScratchKind, RelativePath: b.RelativePath, Directory: domain.DirectoryIdentity{Device: "18446744073709551615", Inode: "9007199254740993"}})
		s.must(err)
	}
	raw, err := encode(state)
	s.must(err)
	key, err := recordKey(b.Identity)
	s.must(err)
	return state, key, raw
}

func (s *retentionStore) cleanupFailure(phase domain.Phase) *domain.Failure {
	switch phase {
	case domain.Failed:
		return &domain.Failure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "native-workspace"}
	case domain.OutcomeUnknown:
		return &domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}
	}
	return nil
}

var cleanupPhases = []domain.Phase{domain.Prepared, domain.Completed, domain.Failed, domain.OutcomeUnknown}

func (s *retentionStore) scratchGroup() {
	run := s.uuid()
	switch s.rng.IntN(3) {
	case 0: // an unfinished creation, alone
		_, key, raw := s.scratch(run, false)
		s.group(true, retentionRecord{key: key, raw: raw})
	case 1: // a completed creation and its cleanup child
		creation, key, raw := s.scratch(run, true)
		phase := cleanupPhases[s.rng.IntN(len(cleanupPhases))]
		base, err := domain.NewScratchCleanup(creation)
		s.must(err)
		child, err := domain.RestoreScratchCleanup(base.Binding(), phase, s.cleanupFailure(phase))
		s.must(err)
		childRaw, err := encodeScratchCleanup(child)
		s.must(err)
		childKey, err := scratchCleanupKey(creation.Binding().Identity)
		s.must(err)
		s.group(phase == domain.Prepared || phase == domain.OutcomeUnknown, retentionRecord{key: key, raw: raw}, retentionRecord{key: childKey, raw: childRaw, links: []string{key}})
	default: // a completed creation, a file mutation and the file cleanup
		creation, key, raw := s.scratch(run, true)
		_, _, base := connectorV3Fixture(s.t)
		b := base.Binding()
		b.Identity.OperationID = "file-" + run
		b.RelativePath = creation.Binding().RelativePath + "/check.txt"
		prepared, err := domain.NewPrepared(b)
		s.must(err)
		file, err := prepared.Complete(domain.Receipt{Operation: domain.WriteKind, RelativePath: b.RelativePath, AfterSHA256: strings.Repeat("b", 64)})
		s.must(err)
		fileRaw, err := encode(file)
		s.must(err)
		fileKey, err := recordKey(b.Identity)
		s.must(err)
		inventory, err := domain.NewScratchFileInventory(creation, file, domain.DirectoryIdentity{Device: "7", Inode: "40"})
		s.must(err)
		phase := cleanupPhases[s.rng.IntN(len(cleanupPhases))]
		child, err := domain.RestoreScratchFileCleanup(*inventory, phase, s.cleanupFailure(phase))
		s.must(err)
		childRaw, err := encodeScratchFileCleanup(child)
		s.must(err)
		childKey, err := scratchCleanupKey(creation.Binding().Identity)
		s.must(err)
		s.group(phase == domain.Prepared || phase == domain.OutcomeUnknown,
			retentionRecord{key: key, raw: raw}, retentionRecord{key: fileKey, raw: fileRaw, links: []string{key}},
			retentionRecord{key: childKey, raw: childRaw, links: []string{key, fileKey}})
	}
}

func (s *retentionStore) selfTest() {
	run := s.uuid()
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: run, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 2}
	var (
		phase  domain.Phase
		result *domain.SelfTestResult
		marker domain.SelfTestMarkerPhase
	)
	switch s.rng.IntN(4) {
	case 0: // settled
		phase, marker = domain.Failed, domain.SelfTestMarkerSettled
		result = &domain.SelfTestResult{Status: "failed", Steps: []domain.SelfTestStep{{Name: "scratch", Status: "fail", Operation: run}}}
	case 1: // settling over a finished parent
		phase, marker = domain.Failed, domain.SelfTestMarkerSettling
		result = &domain.SelfTestResult{Status: "failed", Steps: []domain.SelfTestStep{{Name: "scratch", Status: "fail", Operation: run}}}
	case 2: // selected, the parent never finished
		phase, marker = domain.Prepared, domain.SelfTestMarkerSelected
	default:
		phase, marker, result = domain.OutcomeUnknown, domain.SelfTestMarkerSelected, &domain.SelfTestResult{Status: "unknown"}
	}
	parent, err := domain.RestoreSelfTest(b, phase, result)
	s.must(err)
	parentRaw, err := encodeSelfTest(parent)
	s.must(err)
	parentKey, err := selfTestKey(b.Identity)
	s.must(err)
	mk, err := domain.RestoreSelfTestMarker(b, marker)
	s.must(err)
	markerRaw, err := encodeSelfTestMarker(mk)
	s.must(err)
	markerKey, err := selfTestMarkerKey(b)
	s.must(err)
	// Selected and settling markers are unfinished business; only a finished
	// parent with a settled marker is settled history.
	s.group(marker != domain.SelfTestMarkerSettled, retentionRecord{key: parentKey, raw: parentRaw}, retentionRecord{key: markerKey, raw: markerRaw, links: []string{parentKey}})
}

func (s *retentionStore) mutation() {
	_, _, owner := ownerFixture(s.t)
	b := owner.Binding()
	b.Identity.OperationID = fmt.Sprintf("single-%d", s.n)
	s.n++
	state, err := domain.NewPrepared(b)
	s.must(err)
	protected := s.rng.IntN(3) == 0
	if !protected {
		state, err = state.Complete(domain.Receipt{Operation: domain.WriteKind, RelativePath: "file.md", Bytes: 12, AfterSHA256: strings.Repeat("b", 64)})
		s.must(err)
	}
	raw, err := encode(state)
	s.must(err)
	key, err := recordKey(b.Identity)
	s.must(err)
	s.group(protected, retentionRecord{key: key, raw: raw})
}

func newRetentionStore(t *testing.T, seed uint64, groups int) *retentionStore {
	t.Helper()
	s := &retentionStore{t: t, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b9)), selection: SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}}
	for i := 0; i < groups; i++ {
		switch s.rng.IntN(5) {
		case 0, 1:
			s.process()
		case 2:
			s.scratchGroup()
		case 3:
			s.selfTest()
		default:
			s.mutation()
		}
	}
	return s
}

func (s *retentionStore) qualify(t *testing.T, drop map[string]bool) error {
	t.Helper()
	var kept []settledBytes
	for _, e := range s.entries {
		if !drop[e.key] {
			kept = append(kept, e)
		}
	}
	_, err := qualifyProcessHistoryBoundedContext(context.Background(), kept, s.selection, len(kept))
	return err
}

// pruneAll applies passes of the largest batch the planner allows until it
// finds nothing more, as the executor does across passes.
func pruneAll(t *testing.T, members []retentionMember) (map[string]bool, []retentionMember) {
	t.Helper()
	drop := map[string]bool{}
	for {
		plan := mustPlan(t, retentionPolicy{groups: 1, batch: 1 << 20}, openTrust(), members)
		if len(plan.groups) == 0 {
			return drop, members
		}
		if len(plan.groups) > retentionBatch {
			t.Fatalf("a pass selected %d groups", len(plan.groups))
		}
		for _, g := range plan.groups {
			for _, key := range g.keys {
				drop[key] = true
			}
		}
		var rest []retentionMember
		for _, m := range members {
			if !drop[m.key] {
				rest = append(rest, m)
			}
		}
		members = rest
	}
}

func TestRetentionPlanQualifierPassesAfterEveryPlanOnRandomGroupGraphs(t *testing.T) {
	policies := []retentionPolicy{eager(), {groups: 1, batch: 1}, {groups: 1, batch: 3}, {}, {groups: 2, bytes: 1 << 10, batch: 5}}
	planned, deleted := 0, 0
	for seed := uint64(1); seed <= 60; seed++ {
		store := newRetentionStore(t, seed, 1+int(seed%37))
		if err := store.qualify(t, nil); err != nil {
			t.Fatalf("seed %d: the generated store does not qualify: %v", seed, err)
		}
		for _, policy := range policies {
			plan := mustPlan(t, policy, openTrust(), store.members)
			drop := map[string]bool{}
			for _, g := range plan.groups {
				for _, key := range g.keys {
					drop[key] = true
				}
			}
			planned++
			deleted += len(plan.groups)
			if err := store.qualify(t, drop); err != nil {
				t.Fatalf("seed %d policy %+v: the plan left an unqualified store: %v", seed, policy, err)
			}
			// Ground truth from the generator, independent of the planner.
			full := policy.bounded()
			wantPrunable := 0
			for _, g := range store.groups {
				gone := 0
				for _, key := range g.keys {
					if drop[key] {
						gone++
					}
				}
				if gone != 0 && gone != len(g.keys) {
					t.Fatalf("seed %d: group %v was split by the plan", seed, g.keys)
				}
				if gone > 0 && (g.protected && g.age < 30*day || !g.protected && g.age <= 7*day) {
					t.Fatalf("seed %d: group %v (protected=%v, age %v) was deleted inside its floor", seed, g.keys, g.protected, g.age)
				}
				if g.protected && g.age >= 30*day || !g.protected && g.age > 7*day {
					wantPrunable++
				}
			}
			if plan.prunable != wantPrunable {
				t.Fatalf("seed %d: planner counted %d prunable groups, the generator %d", seed, plan.prunable, wantPrunable)
			}
			if plan.pass && len(plan.groups) != min(wantPrunable, full.batch) {
				t.Fatalf("seed %d: a pass selected %d of %d prunable groups (batch %d)", seed, len(plan.groups), wantPrunable, full.batch)
			}
		}
		// Repeating the plan on what is left converges and keeps qualifying.
		drop, rest := pruneAll(t, store.members)
		if err := store.qualify(t, drop); err != nil {
			t.Fatalf("seed %d: the full prune left an unqualified store: %v", seed, err)
		}
		if again := mustPlan(t, retentionPolicy{groups: 1}, openTrust(), rest); again.prunable != 0 || len(again.groups) != 0 {
			t.Fatalf("seed %d: a second plan found more to delete: %+v", seed, again)
		}
	}
	if deleted < 100 {
		t.Fatalf("the property ran over too little: %d plans deleted %d groups", planned, deleted)
	}
}

// Without its links the planner would split groups. The qualifier must notice,
// or the property above proves nothing about group integrity.
func TestRetentionPlanPropertyDetectsGroupsSplitByMissingLinks(t *testing.T) {
	failures := 0
	for seed := uint64(1); seed <= 60; seed++ {
		store := newRetentionStore(t, seed, 20+int(seed%15))
		unlinked := slices.Clone(store.members)
		for i := range unlinked {
			unlinked[i].links = nil
		}
		drop, _ := pruneAll(t, unlinked)
		if store.qualify(t, drop) != nil {
			failures++
		}
	}
	if failures < 20 {
		t.Fatalf("the qualifier noticed a split group in only %d of 60 stores", failures)
	}
}
