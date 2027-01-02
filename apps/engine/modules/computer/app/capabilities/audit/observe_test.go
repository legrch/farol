package audit

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestTerminalKeepsTheClientOfTheStoredStart(t *testing.T) {
	s, store, _ := composed(t)
	fact := ended()
	fact.Client = identity.ClaudeLocal
	// ChatGPT tried the same operation ID first.
	appended(t, s, startedEntry(t, 1, audit.ChatGPT))
	if got := s.record(process, fact); got != audit.Unavailable {
		t.Fatal("the end was given to another client", got)
	}
	appended(t, s, startedEntry(t, 2, audit.Claude))
	if got := s.record(process, fact); got != "recorded" || len(store.entries) != 3 || store.entries[2].Source != "Claude" {
		t.Fatal(got, store.entries)
	}
}

func TestTheEndOfAStartedProcessIsAppended(t *testing.T) {
	s, store, now := composed(t)
	source := &ends{}
	s.Ends = source
	appended(t, s, startedEntry(t, 1, audit.ChatGPT))
	ctx := context.Background()
	if observe(t, s, ctx) != "" || source.reads != 1 || observe(t, s, ctx) != "" || source.reads != 1 {
		t.Fatal("no backoff", source.reads)
	}
	now.now = now.now.Add(time.Minute)
	source.fact, source.found = ended(), true
	if got := observe(t, s, ctx); got != "recorded" || len(store.entries) != 2 {
		t.Fatal(got, len(store.entries))
	}
	now.now = now.now.Add(time.Hour)
	if observe(t, s, ctx) != "" || source.reads != 2 {
		t.Fatal("read an ended process", source.reads)
	}
}

func TestACrossedReadOrAnEndingRunWritesNothingAndIsNotRepeated(t *testing.T) {
	for _, name := range []string{"crossed", "ending"} {
		s, store, now := composed(t)
		ctx, cancel := context.WithCancel(context.Background())
		source := &ends{
			fact:  ended(),
			found: true,
		}
		if name == "crossed" {
			source.fact.RuntimeID = "previous"
		} else {
			source.then = cancel
		}
		s.Ends = source
		appended(t, s, startedEntry(t, 1, audit.ChatGPT))
		if observe(t, s, ctx) != "" || len(store.entries) != 1 {
			t.Fatal(name)
		}
		now.now = now.now.Add(time.Hour)
		source.then = nil
		if observe(t, s, context.Background()) != "" || source.reads != 1 {
			t.Fatal(name, "read again")
		}
		cancel()
	}
}

func TestRetentionRunsOnceADayEvenWithNoProcesses(t *testing.T) {
	s, store, now := composed(t)
	ctx := context.Background()
	observe(t, s, ctx)
	observe(t, s, ctx)
	now.now = now.now.Add(25 * time.Hour)
	observe(t, s, ctx)
	if store.pruned != 2 {
		t.Fatal(store.pruned)
	}
}

func TestTheTurnsOfAQuietLogReadItOnce(t *testing.T) {
	s, store, now := composed(t)
	source := &ends{}
	s.Ends = source
	// An hour of turns, and how often they read the log.
	hour := func() int {
		before := store.reads
		for range 2400 {
			observe(t, s, context.Background())
			now.now = now.now.Add(1500 * time.Millisecond)
		}
		return store.reads - before
	}
	if first, next := hour(), hour(); first != 1 || next != 0 {
		t.Fatal("an unused log was read", first, next)
	}
	// A running command's end is still looked for, from what was read of its start.
	appended(t, s, startedEntry(t, 1, audit.ChatGPT))
	if got := hour(); got != 1 || source.reads == 0 {
		t.Fatal("a running command", got, source.reads)
	}
	source.fact, source.found = ended(), true
	now.now = now.now.Add(time.Hour)
	before := source.reads
	if got := observe(t, s, context.Background()); got != "recorded" || source.reads != before+1 {
		t.Fatal("its end", got, source.reads-before)
	}
	if next, later := hour(), hour(); next != 1 || later != 0 {
		t.Fatal("after its end", next, later)
	}
}

// Only a log that read whole is remembered: damage that clears without a write,
// as a fragment completed by another process does, is seen on the next turn.
func TestALogThatDidNotReadWholeIsReadAgain(t *testing.T) {
	s, store, _ := composed(t)
	source := &ends{
		fact:  ended(),
		found: true,
	}
	s.Ends = source
	appended(t, s, startedEntry(t, 1, audit.ChatGPT))
	ctx := context.Background()
	store.incomplete = true
	before := store.reads
	if observe(t, s, ctx) != "" || store.reads != before+1 {
		t.Fatal("an incomplete log", store.reads-before)
	}
	store.incomplete, store.corrupt = false, 1
	if observe(t, s, ctx) != "" || store.reads != before+2 {
		t.Fatal("a corrupt log after an incomplete one", store.reads-before)
	}
	if observe(t, s, ctx) != "" || store.reads != before+3 || source.reads != 0 {
		t.Fatal("a corrupt log", store.reads-before, source.reads)
	}
	store.corrupt = 0
	if got := observe(t, s, ctx); got != "recorded" || source.reads != 1 {
		t.Fatal("once whole", got, source.reads)
	}
}

// An end whose write was not confirmed leaves nothing remembered of the log,
// whether or not the line reached it, and is never written again.
func TestAnUncertainEndIsReadAfreshAndNotWrittenAgain(t *testing.T) {
	for _, name := range []string{"refused", "lost"} {
		s, store, now := composed(t)
		source := &ends{
			fact:  ended(),
			found: true,
		}
		s.Ends = source
		appended(t, s, startedEntry(t, 1, audit.ChatGPT))
		store.fail, store.lose = name == "refused", name == "lost"
		if got := observe(t, s, context.Background()); got != "unknown" {
			t.Fatal(name, got)
		}
		store.fail, store.lose = false, false
		reads, appends := store.reads, store.appends
		now.now = now.now.Add(time.Hour)
		if got := observe(t, s, context.Background()); got != "" || store.reads != reads+1 {
			t.Fatal(name, "not read again", got, store.reads-reads)
		}
		if store.appends != appends || source.reads != 1 {
			t.Fatal(name, "written again", store.appends-appends, source.reads)
		}
	}
}

// Where no start is proven later than the damage, no process is even asked for
// its end.
func TestADamagedLineStopsTheObservationOfEarlierStarts(t *testing.T) {
	s, store, _ := composed(t)
	source := &ends{
		fact:  ended(),
		found: true,
	}
	s.Ends = source
	appended(t, s, startedEntry(t, 1, audit.ChatGPT))
	store.corrupt = 1
	store.undamaged = map[string]bool{}
	if got := observe(t, s, context.Background()); got != "" || len(store.entries) != 1 || source.reads != 0 {
		t.Fatal(got, len(store.entries), source.reads)
	}
}

type ends struct {
	fact  audit.Fact
	found bool
	reads int
	then  func()
}

func (e *ends) ProcessEnd(context.Context, audit.Reference) *audit.Fact {
	e.reads++
	if e.then != nil {
		e.then()
	}
	if !e.found {
		return nil
	}
	value := e.fact
	return &value
}

func observe(t *testing.T, s *Capability, ctx context.Context) string {
	t.Helper()
	recorded, err := s.Observe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return recorded
}

// A damaged line can hold the end only of a process started before it.
func TestADamagedLineDoesNotStopTheEndsOfLaterStarts(t *testing.T) {
	s, store, _ := composed(t)
	s.Ends = &ends{
		fact:  ended(),
		found: true,
	}
	appended(t, s, startedEntry(t, 1, audit.ChatGPT))
	store.corrupt = 1
	store.undamaged = map[string]bool{store.entries[0].ID: true}
	if got := observe(t, s, context.Background()); got != "recorded" || len(store.entries) != 2 {
		t.Fatal(got, len(store.entries))
	}
}

var process = audit.Reference{
	Owner:       "computer.process",
	OperationID: "op",
	BuildID:     "build",
	RuntimeID:   "runtime",
	Binding:     "requested",
}

func ended() audit.Fact {
	code := uint32(3)
	return audit.Fact{
		Client:      identity.ChatGPT,
		OperationID: "op",
		BuildID:     "build",
		RuntimeID:   "runtime",
		ExitCode:    &code,
		Facts: audit.Facts{
			RootWaited:        true,
			OutputDrained:     true,
			GroupCleanup:      "confirmed",
			DescendantCleanup: "confirmed",
		},
	}
}

func startedEntry(t *testing.T, id int, source audit.Source) []byte {
	t.Helper()
	ref := process
	generation := "generation"
	ref.BackendGeneration = &generation
	return entry(t, id, map[string]any{
		"source":       source,
		"kind":         "computer_shell_start",
		"outcome":      "unknown",
		"code":         "PROCESS_OUTCOME_UNKNOWN",
		"operationRef": ref,
		"subjectRef":   nil,
	})
}

func TestAnEndIsRecordedOnceForAStartTheLogHolds(t *testing.T) {
	s, store, _ := composed(t)
	if got := s.record(process, ended()); got != audit.Unavailable {
		t.Fatal("without a start", got)
	}
	appended(t, s, startedEntry(t, 1, audit.ChatGPT))
	for _, damage := range []func(){func() { store.corrupt = 1 }, func() { store.corrupt, store.incomplete = 0, true }} {
		damage()
		if got := s.record(process, ended()); got != audit.Unavailable {
			t.Fatal("over a damaged view", got)
		}
	}
	store.incomplete = false
	if got := s.record(process, ended()); got != "recorded" {
		t.Fatal(got)
	}
	if got := s.record(process, ended()); got != "duplicate" {
		t.Fatal(got)
	}
	other := ended()
	other.Facts.TimedOut = true
	if got := s.record(process, other); got != "conflict" {
		t.Fatal(got)
	}
	bad := ended()
	bad.Facts.OutputDrained = false
	if got := s.record(process, bad); got != audit.Unavailable || len(store.entries) != 2 {
		t.Fatal(got, len(store.entries))
	}
}

func TestAnUncertainObservationIsNeverWrittenAgain(t *testing.T) {
	for name, damage := range map[string]func(*memory){
		"failed write": func(m *memory) { m.fail = true },
		"lost answer":  func(m *memory) { m.lose = true },
		"not retained": func(m *memory) { m.hide = true },
	} {
		s, store, _ := composed(t)
		appended(t, s, startedEntry(t, 1, audit.ChatGPT))
		damage(store)
		if got := s.record(process, ended()); got != audit.AppendUnknown {
			t.Fatal(name, got)
		}
		store.fail, store.lose, store.hide = false, false, false
		writes := store.appends
		if got := s.record(process, ended()); got != audit.AppendUnknown || store.appends != writes {
			t.Fatal(name, "written again", got)
		}
	}
}

func TestPastTheUncertainBoundNothingMoreIsRecorded(t *testing.T) {
	s, store, _ := composed(t)
	appended(t, s, startedEntry(t, 1, audit.ChatGPT))
	for n := range unknownLimit {
		s.unknown[audit.Process{OperationID: string(rune(n + 1000))}] = true
	}
	writes := store.appends
	if got := s.record(process, ended()); got != audit.Unavailable || store.appends != writes {
		t.Fatal(got)
	}
}

func TestOnlyTheObserverCanAppendAnEnd(t *testing.T) {
	s, store, _ := composed(t)
	s.Ends = &ends{
		fact:  ended(),
		found: true,
	}
	appended(t, s, startedEntry(t, 1, audit.ChatGPT), startedEntry(t, 2, audit.Claude))
	owner, other := identity.ChatGPT, identity.ClaudeLocal
	for _, sender := range []*identity.Client{nil, &owner, &other} {
		source := audit.ChatGPT
		if sender != nil {
			source = audit.SourceOf(*sender)
		}
		forged := entry(t, 3, map[string]any{
			"source":       source,
			"kind":         "computer.process.terminal",
			"operationRef": process,
			"subjectRef":   nil,
		})
		appended, err := s.Append(t.Context(), capabilityport.AppendParams{
			Writer:   writer,
			Items:    []audit.Item{{Client: sender, Event: forged}},
			Counters: nil,
			GivenUp:  nil,
		})
		if err != nil || len(appended.Entries) != 1 || appended.Entries[0] != audit.AppendRefused {
			t.Error("a sender supplied a process end", appended, err)
		}
	}
	if got := observe(t, s, t.Context()); got != "recorded" || len(store.entries) != 3 || store.entries[2].Source != "ChatGPT" {
		t.Fatal("lost the engine's end", got, len(store.entries))
	}
}

func TestAnotherSourcesEndDoesNotSettleAStart(t *testing.T) {
	s, store, _ := composed(t)
	s.Ends = &ends{
		fact:  ended(),
		found: true,
	}
	appended(t, s, startedEntry(t, 1, audit.ChatGPT))
	foreign := ended()
	foreign.Client = identity.ClaudeLocal
	prior, ok := audit.Terminal(store.NewID(), start.Add(2*time.Millisecond).UnixMilli(), audit.Claude, process, foreign)
	if !ok {
		t.Fatal("invalid earlier end")
	}
	if err := store.AppendEntries([]audit.Entry{prior}); err != nil {
		t.Fatal(err)
	}
	if got := observe(t, s, t.Context()); got != "recorded" || len(store.entries) != 3 || store.entries[2].Source != "ChatGPT" {
		t.Fatal("another client's end hid the real end", got, store.entries)
	}
}
