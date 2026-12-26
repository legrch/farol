package update

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// harness drives one lifetime by hand. Publications are answered at once, as a
// synchronous renderer would; every other effect waits for the test.
type harness struct {
	t       *testing.T
	state   State
	now     Clock
	call    uint64
	effects []Effect // since the last clear
	held    []Effect
	done    []Completion
	holding bool // publications wait to be answered like any other effect
}

func allPorts() Ports {
	return Ports{
		ReadAutomatic: true, WriteAutomatic: true, ReadOnQuit: true, WriteOnQuit: true,
		Notice: true, NoticeSeen: true, FailureResolved: true, PrepareLocal: true, ApplyOnQuit: true,
	}
}

func start(t *testing.T, ports Ports) *harness {
	return &harness{t: t, state: New(ports), now: Clock{Milliseconds: 1_000, Read: true}}
}

func (h *harness) apply(input Input) Output {
	h.t.Helper()
	state, out := Reduce(h.state, h.now, input)
	h.state = state
	h.done = append(h.done, out.Completed...)
	for _, effect := range out.Effects {
		h.effects = append(h.effects, effect)
		switch {
		case effect.ID == 0:
		case effect.Kind == Publish && !h.holding:
			h.apply(Reply{effect.ID, Done{}})
		default:
			h.held = append(h.held, effect)
		}
	}
	return out
}

func (h *harness) do(command Command) Output {
	h.t.Helper()
	h.effects, h.done = nil, nil
	h.call++
	command.Call = h.call
	return h.apply(command)
}

func (h *harness) waiting(kind EffectKind) Effect {
	h.t.Helper()
	for _, effect := range h.held {
		if effect.Kind == kind {
			return effect
		}
	}
	h.t.Fatalf("no outstanding %s in %v", kind, h.held)
	return Effect{}
}

// latest is the newest effect still waited for.
func (h *harness) latest() Effect {
	h.t.Helper()
	if len(h.held) == 0 {
		h.t.Fatal("nothing outstanding")
	}
	return h.held[len(h.held)-1]
}

func (h *harness) answer(kind EffectKind, answer Answer) Output {
	h.t.Helper()
	effect := h.waiting(kind)
	h.held = slices.DeleteFunc(h.held, func(held Effect) bool { return held.ID == effect.ID })
	h.effects, h.done = nil, nil
	out := h.apply(Reply{effect.ID, answer})
	if out.Rejection != Applied {
		h.t.Fatalf("%s rejected %#v: %d", kind, answer, out.Rejection)
	}
	return out
}

func (h *harness) kinds() []EffectKind {
	out := []EffectKind{}
	for _, effect := range h.effects {
		if effect.Kind != Publish {
			out = append(out, effect.Kind)
		}
	}
	return out
}

func (h *harness) sent(kinds ...EffectKind) {
	h.t.Helper()
	if got := h.kinds(); !slices.Equal(got, kinds) && len(got)+len(kinds) != 0 {
		h.t.Fatalf("effects %v, want %v", got, kinds)
	}
}

var packageA = Package{
	Handle: "stage-a", Version: "2.0.0", BuildID: "build-a", ArchiveSHA256: "archive-a", ArtifactSHA256: "artifact-a",
}

var packageB = Package{
	Handle: "stage-b", Version: "3.0.0", BuildID: "build-b", ArchiveSHA256: "archive-b", ArtifactSHA256: "artifact-b",
}

func foundA() Found { return foundOf("2.0.0", "build-a") }

func foundOf(version, build string) Found {
	return Found{Available: true, Version: version, BuildID: build, Choices: Choices{Read: true}}
}

// foundNone is a search without a newer release.
func foundNone() Found { return Found{Choices: Choices{Read: true}} }

// initialized answers startup with the given automatic choice.
func initialized(t *testing.T, automatic Preference, restored Restored) *harness {
	t.Helper()
	h := start(t, Ports{
		ReadAutomatic: true, WriteAutomatic: true, ReadOnQuit: true, WriteOnQuit: true,
		PrepareLocal: true, ApplyOnQuit: true,
	})
	h.do(Command{Kind: Initialize})
	h.answer(ReadQuitPreference, Preference{Status: Confirmed, Scope: OnNormalQuit})
	h.answer(ReadAutomatic, automatic)
	h.answer(RecoverRetained, restored)
	return h
}

var (
	off  = Preference{Status: Confirmed}
	auto = Preference{Status: Confirmed, Enabled: true}
	full = Preference{Status: Confirmed, Enabled: true, Scope: DownloadAndInstall}
)

func available(t *testing.T, automatic Preference) *harness {
	t.Helper()
	h := initialized(t, automatic, Restored{})
	h.do(Command{Kind: Check, Manual: true})
	h.answer(Discover, foundA())
	return h
}

func ready(t *testing.T, automatic Preference) *harness {
	t.Helper()
	return initialized(t, automatic, Restored{Retained: true, Package: packageA})
}

func TestReduceRefusesWhatItCannotApply(t *testing.T) {
	h := available(t, off)
	h.do(Command{Kind: Download})
	download := h.waiting(Transfer)
	before := h.state
	for name, refused := range map[string]struct {
		input Input
		want  Rejection
	}{
		"no input":        {nil, Unsupported},
		"pointer":         {&Command{Call: 1, Kind: Check}, Unsupported},
		"unknown command": {Command{Call: 1, Kind: "install"}, Unsupported},
		"no call":         {Command{Kind: Check}, Unsupported},
		"wrong kind":      {Reply{download.ID, Found{}}, Mismatched},
		"notice bound":    {Reply{download.ID, Expired{}}, Mismatched},
		"nil answer":      {Reply{download.ID, nil}, Mismatched},
		"pointer answer":  {Reply{download.ID, &Staged{packageA}}, Mismatched},
		"never issued":    {Reply{download.ID + 7, Lost{}}, NotOutstanding},
		"no identity":     {Reply{0, Lost{}}, NotOutstanding},
		"answered":        {Reply{download.ID - 1, Done{}}, NotOutstanding},
		"other report":    {Report{download.ID - 1, Progress{Stage: Verifying}}, NotOutstanding},
		"unnumbered":      {Report{0, Progress{Stage: Verifying}}, NotOutstanding},
	} {
		state, out := Reduce(before, h.now, refused.input)
		if out.Rejection != refused.want || len(out.Effects) != 0 || len(out.Completed) != 0 {
			t.Errorf("%s: %+v", name, out)
		}
		if !reflect.DeepEqual(state, before) {
			t.Errorf("%s: state changed", name)
		}
	}
}

func TestSecondAnswerChangesNothing(t *testing.T) {
	h := available(t, off)
	h.do(Command{Kind: Download})
	download := h.waiting(Transfer)
	h.answer(Transfer, Lost{})
	before := h.state
	state, out := Reduce(before, h.now, Reply{download.ID, Staged{packageA}})
	if out.Rejection != NotOutstanding || len(out.Effects) != 0 || !reflect.DeepEqual(state, before) {
		t.Fatalf("a late answer was applied: %+v", out)
	}
}

// --- properties ---

type chaos struct {
	rng *rand.Rand
}

func pick[T any](c chaos, values ...T) T { return values[c.rng.IntN(len(values))] }

func (c chaos) code() string {
	return pick(c, append([]string{"UPDATE_OFFLINE", "UPDATE_STAGING_OUTCOME_UNKNOWN", "UPDATE_UNCLASSIFIED",
		"UPDATE_DOWNLOAD_STAGE_CHANGED", "bad code", ""}, append(recheckable, confirmedOnly...)...)...)
}

func (c chaos) command() Command {
	command := Command{
		Kind: pick(c, Initialize, Check, ManualCheck, ScheduledCheck, Download, Skip, Later, Restart, ConfirmRestart,
			PrepareLocal, Close, ApplyOnQuit, Acknowledge, SetAutomatic, SetOnQuit,
			Check, ManualCheck, ScheduledCheck, Download, Restart, Acknowledge, SetAutomatic),
		Manual:      c.rng.IntN(2) == 0,
		Version:     pick(c, "2.0.0", "3.0.0", ""),
		Replacing:   c.rng.IntN(2) == 0,
		BuildID:     pick(c, "build-a", "build-b"),
		Key:         pick(c, "key", "other"),
		Enabled:     c.rng.IntN(4) != 0,
		Scope:       pick(c, "", DownloadAndInstall, "other"),
		Request:     QuitRequest{pick(c, OrdinaryQuit, OrdinaryQuit, "restart"), pick(c, int64(1), 1<<40, -1)},
		Eligibility: pick(c, Eligible, Eligible, Unconfirmed, RequiresRelaunch),
	}
	// Closing ends the interesting part of a run, so it is rarer.
	if (command.Kind == Close || command.Kind == ApplyOnQuit) && c.rng.IntN(4) != 0 {
		command.Kind = ScheduledCheck
	}
	return command
}

func (c chaos) answer(effect Effect) Answer {
	if c.rng.IntN(7) == 0 {
		return Lost{}
	}
	refused := Refused{Code: c.code(), Recovery: pick(c, Unstated, Required, NotRequired)}
	rarely := c.rng.IntN(5) == 0
	switch effect.Kind {
	case Publish:
		return Done{}
	case RecoverRetained:
		if rarely {
			return refused
		}
		return pick(c, Restored{}, Restored{Retained: true, Package: packageA}, Restored{})
	case Discover:
		if rarely {
			return refused
		}
		found := foundA()
		found.DeclinedBuildID = pick(c, "", "build-a")
		found.Choices = Choices{c.rng.IntN(8) != 0, pick(c, "", "", "2.0.0"), pick(c, "", "2.0.0")}
		return pick(c, foundNone(), foundA(), foundA(), foundOf("3.0.0", "build-b"), found)
	case Transfer, Import:
		if rarely {
			return refused
		}
		return pick(c, Staged{packageA}, Staged{packageA}, Staged{packageB})
	case Retain, SkipBuild, DeferBuild:
		if rarely {
			return refused
		}
		return Done{}
	case Apply, ApplyQuitting:
		return pick(c, Handoff{Status: Accepted}, Handoff{Blocked, c.code()}, Handoff{Blocked, "UPDATE_WORK_PENDING"},
			Handoff{Unknown, c.code()}, Handoff{Status: "lost"})
	case DescribeNotice:
		if rarely {
			return Expired{}
		}
		return pick(c, Notice{Key: "key"}, Notice{Key: "other", Seen: true}, Notice{Key: "key", BlockedBy: "UPDATE_OFFLINE"})
	case MarkSeen, ResolveFailure:
		if rarely {
			return pick[Answer](c, refused, Expired{})
		}
		return Done{}
	case ReadAutomatic:
		return pick(c, off, auto, full, full, Preference{Status: PreferenceUnknown, Code: c.code()})
	case ReadQuitPreference:
		consent := Preference{Status: Confirmed, Scope: OnNormalQuit, Enabled: true}
		return pick(c, consent, consent, Preference{Status: Confirmed, Scope: OnNormalQuit}, Preference{})
	case WriteAutomatic:
		echo := Preference{Status: Confirmed, Enabled: effect.Enabled, Scope: effect.Scope}
		return pick(c, echo, echo, echo, off, Preference{Status: PreferenceRefused, Code: c.code()},
			Preference{Status: PreferenceUnknown, Code: c.code()})
	default:
		echo := Preference{Status: Confirmed, Enabled: effect.Enabled, Scope: OnNormalQuit}
		return pick(c, echo, echo, echo, Preference{}, Preference{Status: PreferenceRefused, Code: c.code()})
	}
}

// work is the effect kinds that stage, choose or dispatch an update. None may
// follow one of them whose outcome is unknown.
var work = []EffectKind{
	Discover, Transfer, Import, Retain, SkipBuild, DeferBuild, Apply, ApplyQuitting,
}

// leavesUnknown is whether this answer leaves a possible effect unresolved.
func leavesUnknown(kind EffectKind, answer Answer) bool {
	switch value := answer.(type) {
	case Lost:
		return kind == RecoverRetained || kind != Discover && slices.Contains(work, kind)
	case Handoff:
		return value.Status != Accepted && value.Status != Blocked || value.Code == "" && value.Status == Blocked
	case Refused:
		return (kind == RecoverRetained || slices.Contains(work, kind)) && Unresolved(value.Code)
	default:
		return false
	}
}

// exclusive is the class of an effect of which at most one is outstanding.
func exclusive(kind EffectKind) string {
	switch kind {
	case WriteAutomatic, WriteQuitPreference:
		return "write"
	case MarkSeen:
		return "seen"
	default:
		return "lane"
	}
}

type world struct {
	t           *testing.T
	chaos       chaos
	state       State
	now         Clock
	outstanding []Effect
	answered    []uint64
	download    uint64
	calls       map[uint64]int
	unknown     bool
	lost        map[EffectKind]bool
	seen        map[EffectKind]int
	asked       map[uint64]bool // calls of the commands that ask for a download or restart
	withdrawn   map[EffectKind]int
	history     []State
	copies      []State
}

// duplicate shares nothing with the state it copies.
func duplicate(state State) State {
	state.closers, state.quitters = slices.Clone(state.closers), slices.Clone(state.quitters)
	return state
}

func (w *world) apply(input Input) {
	before := w.state
	untouched := duplicate(before)
	w.history, w.copies = append(w.history, before), append(w.copies, untouched)
	state, out := Reduce(before, w.now, input)
	if !reflect.DeepEqual(before, untouched) {
		w.t.Fatalf("input state changed by %#v", input)
	}
	w.state = state
	if out.Rejection != Applied {
		if !reflect.DeepEqual(state, before) || len(out.Effects)+len(out.Completed) != 0 {
			w.t.Fatalf("a rejected input changed something: %#v %+v", input, out)
		}
		return
	}
	command, isCommand := input.(Command)
	if isCommand {
		w.calls[command.Call] += 0
		switch command.Kind {
		case Download, Restart, ConfirmRestart:
			w.asked[command.Call] = true
		}
	}
	// A fenced result is never replaced, by a weaker view or any other.
	if held := before.view; held.Phase == Failed && held.RecoveryRequired &&
		(state.view.Phase != Failed || !state.view.RecoveryRequired || state.view.Code != held.Code) {
		w.t.Fatalf("fenced %s became %+v on %#v", held.Code, state.view, input)
	}
	if state.lane.after == withdrawn && before.lane.after != withdrawn {
		w.withdrawn[map[operation]EffectKind{downloading: Transfer, restarting: Apply}[state.lane.op]]++
	}
	if reply, ok := input.(Reply); ok {
		index := slices.IndexFunc(w.outstanding, func(effect Effect) bool { return effect.ID == reply.Effect })
		if index < 0 {
			w.t.Fatalf("an answer to no outstanding effect applied: %#v", input)
		}
		effect := w.outstanding[index]
		w.outstanding = slices.Delete(w.outstanding, index, index+1)
		w.answered = append(w.answered, reply.Effect)
		w.unknown = w.unknown || leavesUnknown(effect.Kind, reply.Answer)
		if effect.Kind == WriteAutomatic || effect.Kind == WriteQuitPreference {
			held := state.AutomaticPreference()
			if effect.Kind == WriteQuitPreference {
				held = state.OnQuitPreference()
			}
			if held.Status == PreferenceUnknown {
				w.lost[effect.Kind] = true
			}
		}
	}
	for _, completion := range out.Completed {
		w.calls[completion.Call]++
	}
	wasClosing := before.closed || before.quit.Status != QuitIdle
	cancels := 0
	for _, effect := range out.Effects {
		w.seen[effect.Kind]++
		if effect.Kind == CancelPending {
			cancels++
			if before.closed {
				w.t.Fatal("cancelled twice")
			}
			continue
		}
		w.consented(effect, input)
		if wasClosing && !(before.lane.busy && (effect.Kind == Retain || effect.Kind == ReadAutomatic || effect.Kind == RecoverRetained)) {
			w.t.Fatalf("new effect after close: %s on %#v", effect.Kind, input)
		}
		if w.unknown && slices.Contains(work, effect.Kind) {
			w.t.Fatalf("%s after an unknown outcome, on %#v", effect.Kind, input)
		}
		if w.lost[effect.Kind] {
			w.t.Fatalf("%s rewritten after an unknown write", effect.Kind)
		}
		if effect.ID != 0 {
			for _, other := range w.outstanding {
				if exclusive(other.Kind) == exclusive(effect.Kind) || other.ID == effect.ID {
					w.t.Fatalf("%s beside outstanding %s", effect.Kind, other.Kind)
				}
			}
			if slices.Contains(w.answered, effect.ID) {
				w.t.Fatalf("identity %d reused", effect.ID)
			}
			w.outstanding = append(w.outstanding, effect)
			if effect.Kind == Transfer {
				w.download = effect.ID
			}
		}
	}
	started := state.lane.busy && state.lane.op == downloading && !(before.lane.busy && before.lane.op == downloading)
	if started && !(isCommand && command.Kind == Download) && !(state.automatic.Status == Confirmed && state.automatic.Enabled) {
		w.t.Fatalf("a download started without opt-in: %#v", input)
	}
}

// consented fails when a transfer or an apply leaves without consent at that
// moment. A caller's command is its own consent; work the machine starts needs a
// confirmed opt-in and no write outstanding.
func (w *world) consented(effect Effect, input Input) {
	if effect.Kind != Transfer && effect.Kind != Apply && effect.Kind != ApplyQuitting {
		return
	}
	if effect.Kind != ApplyQuitting && w.asked[w.state.lane.ticket.call] {
		return
	}
	writing := slices.ContainsFunc(w.outstanding, func(held Effect) bool { return exclusive(held.Kind) == "write" })
	choice := w.state.AutomaticPreference()
	confirmed := choice.Status == Confirmed && choice.Enabled
	switch effect.Kind {
	case Apply:
		confirmed = confirmed && choice.Scope == DownloadAndInstall
	case ApplyQuitting:
		confirmed = (&turn{State: w.state}).consent().Status == ""
	}
	if writing || !confirmed {
		w.t.Fatalf("%s without consent (write outstanding %t, %+v) on %#v", effect.Kind, writing, choice, input)
	}
}

func (w *world) reply() {
	effect := w.outstanding[w.chaos.rng.IntN(len(w.outstanding))]
	w.apply(Reply{effect.ID, w.chaos.answer(effect)})
}

func (w *world) step() {
	switch w.chaos.rng.IntN(5) {
	case 0:
		w.now.Milliseconds += pick(w.chaos, int64(1), 300, RecheckMilliseconds)
	case 1:
		if len(w.answered) > 0 {
			w.apply(Reply{pick(w.chaos, w.answered...), pick[Answer](w.chaos, Done{}, Lost{}, Staged{packageA})})
		}
		w.apply(Report{w.download, Progress{pick(w.chaos, Transferring, Verifying, ""), pick(w.chaos, int64(1), 50, 100), 100}})
	}
	w.now.Read = w.chaos.rng.IntN(30) != 0
	if len(w.outstanding) > 0 && w.chaos.rng.IntN(5) < 3 {
		w.reply()
		return
	}
	command := w.chaos.command()
	// A Quit over a ready package is too rare by chance alone.
	if w.state.view.Phase == Ready && w.chaos.rng.IntN(12) == 0 {
		command = Command{Kind: ApplyOnQuit, Request: QuitRequest{OrdinaryQuit, 1 << 40}, Eligibility: Eligible}
	}
	// So is a choice written while an unasked effect is being announced.
	if w.state.lane.after == announced && w.state.lane.ticket.call == 0 && w.chaos.rng.IntN(3) != 0 {
		command = Command{Kind: pick(w.chaos, SetAutomatic, SetOnQuit), Enabled: w.chaos.rng.IntN(2) == 0}
	}
	command.Call = uint64(len(w.calls) + 1)
	w.apply(command)
}

func TestPropertiesUnderRandomInputs(t *testing.T) {
	seen, withdrawals := map[EffectKind]int{}, map[EffectKind]int{}
	for seed := range uint64(700) {
		c := chaos{rand.New(rand.NewPCG(seed, 2026))}
		ports := allPorts()
		ports.Notice, ports.FailureResolved = c.rng.IntN(2) == 0, c.rng.IntN(2) == 0
		ports.ReadAutomatic = c.rng.IntN(5) != 0
		w := &world{
			t: t, chaos: c, state: New(ports), now: Clock{Milliseconds: 1_000, Read: true},
			calls: map[uint64]int{}, lost: map[EffectKind]bool{}, seen: seen,
			asked: map[uint64]bool{}, withdrawn: withdrawals,
		}
		w.apply(Command{Call: 1, Kind: Initialize})
		for range 150 {
			w.step()
		}
		// Answer everything: every command then ends exactly once and nothing
		// stays outstanding.
		for rounds := 0; len(w.outstanding) > 0; rounds++ {
			if rounds > 200 {
				t.Fatalf("seed %d: effects never end: %v", seed, w.outstanding)
			}
			w.reply()
		}
		for call, times := range w.calls {
			if times != 1 {
				t.Fatalf("seed %d: call %d completed %d times", seed, call, times)
			}
		}
		end := w.state
		if end.lane.busy || end.scheduled || end.write.wait.ID != 0 || end.seen.wait.ID != 0 || len(end.closers) != 0 ||
			end.quit.Status == QuitPending {
			t.Fatalf("seed %d: not quiet: %#v", seed, end)
		}
		for index, state := range w.history {
			if !reflect.DeepEqual(state, w.copies[index]) {
				t.Fatalf("seed %d: an earlier state value changed", seed)
			}
		}
	}
	for _, kind := range append([]EffectKind{MarkSeen, ResolveFailure, DescribeNotice, WriteAutomatic, WriteQuitPreference}, work...) {
		if seen[kind] < 10 {
			t.Errorf("the random runs barely reach %s: %d", kind, seen[kind])
		}
	}
	for _, kind := range []EffectKind{Transfer, Apply} {
		if withdrawals[kind] == 0 {
			t.Errorf("the random runs never withdraw an announced %s", kind)
		}
	}
	t.Log("withdrawn", withdrawals)
}
