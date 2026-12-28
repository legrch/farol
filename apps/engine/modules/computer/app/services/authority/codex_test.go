package authority

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// program is the check of a Codex: what it answers, and what comes while it runs.
type program struct {
	w      *world
	answer capability.CodexChecked
	fails  error
	during func()
	// unchanged: a failure that says nothing about the settings.
	unchanged bool
	recorded  connector.Recorded
	asked     []settings.CodexChoice
	calls     []string
	reserved  bool
}

func (p *program) Check(_ context.Context, choice settings.CodexChoice) (capability.CodexChecked, error) {
	p.asked = append(p.asked, choice)
	p.reserved = len(p.w.asked) > 0 || len(p.w.commanded) > 0 || p.w.claimed
	if p.during != nil {
		p.during()
	}
	if p.fails != nil || p.answer.Refused != "" {
		return p.answer, p.fails
	}
	out := p.answer
	out.Report = func(context.Context) { p.calls = append(p.calls, "report") }
	if out.Failed == settings.CodexStale {
		return out, nil
	}
	out.Apply = func(ctx context.Context) (connector.Recorded, error) {
		p.calls = append(p.calls, "apply")
		p.w.note(ctx, "apply")
		return p.recorded, nil
	}
	out.Announce = func(ctx context.Context) func(bool) string {
		p.w.note(ctx, "announce")
		return func(bool) string { return "" }
	}
	if out.Failed != "" {
		out.Unchanged = func(context.Context) bool { return p.unchanged }
	}
	return out, nil
}

// running is an owner whose check of a Codex answers as p says: at first a proven one
// that is saved.
func running(t *testing.T) (*Service, *world, *program) {
	t.Helper()
	s, w := open(t)
	p := &program{w: w, answer: capability.CodexChecked{Found: &settings.Checked{Version: "1.2.3"}}, recorded: connector.Recorded{Status: connector.RecordDone}}
	s.deps.Codex = p
	return s, w, p
}

func selecting() ApplyCommand {
	return ApplyCommand{Command: `{"kind":"host.select-codex"}`, Codex: &settings.CodexChoice{Path: "/c"}}
}

func checking() ApplyCommand {
	return ApplyCommand{Command: `{"kind":"host.verify-codex"}`, Codex: &settings.CodexChoice{}}
}

// The three commands name their file each in its own way, and any other combination
// is refused before a program runs.
func TestACheckOfACodexIsAskedAsItsCommandNamesIt(t *testing.T) {
	file := &settings.Codex{ExecutablePath: "/d", ExecutableSHA256: "x"}
	ask := func(kind, path string, expected *settings.Codex) ApplyCommand {
		return ApplyCommand{Command: kind, Codex: &settings.CodexChoice{Path: path, Expected: expected}}
	}
	const verify, chosen, offered = `{"kind":"host.verify-codex"}`, `{"kind":"host.select-codex"}`, `{"kind":"host.select-discovered-codex","path":"/c"}`
	with := func(change func(*ApplyCommand)) ApplyCommand {
		command := selecting()
		change(&command)
		return command
	}
	for name, row := range map[string]struct {
		command ApplyCommand
		runs    bool
	}{
		"verify": {ask(verify, "", nil), true}, "select": {ask(chosen, "/c", nil), true}, "offered": {ask(offered, "/c", file), true},
		"verify with a path": {ask(verify, "/c", nil), false}, "verify with a file": {ask(verify, "", file), false},
		"select nothing": {ask(chosen, "", nil), false}, "select with a file": {ask(chosen, "/c", file), false},
		"offered without a file": {ask(offered, "/c", nil), false}, "offered nothing": {ask(offered, "", file), false},
		"offered another path":     {ask(offered, "/e", file), false},
		"offered without a digest": {ask(offered, "/c", &settings.Codex{ExecutablePath: "/d"}), false},
		"offered without its path": {ask(offered, "/c", &settings.Codex{ExecutableSHA256: "x"}), false},
		"another command":          {ask(`{"kind":"host.clear-codex"}`, "/c", nil), false},
		"no command":               {ask(`[]`, "/c", nil), false}, "no JSON": {ask(`{`, "/c", nil), false},
		"with a change":           {with(func(c *ApplyCommand) { c.Change = renaming().Change }), false},
		"with an approval":        {with(func(c *ApplyCommand) { c.Add = adding().Add }), false},
		"with a verification":     {with(func(c *ApplyCommand) { c.Verify = verifying().Verify }), false},
		"a command without one":   {ApplyCommand{Command: chosen}, false},
		"a record of the desktop": {ApplyCommand{Command: chosen, Change: &authority.Change{Kind: "codexHost", Input: []byte(`{}`)}}, false},
	} {
		s, w, p := running(t)
		got := asks(t, s, row.command)
		if row.runs != (got.Status == Done && got.Found != nil && len(p.asked) == 1 && p.asked[0] == *row.command.Codex) ||
			!row.runs && (got.Status != Refused || got.Code != codeInput || len(p.asked) != 0 || w.commanded != nil) {
			t.Errorf("%s: %+v, asked %v", name, got, p.asked)
		}
	}
}

// What refuses the command at once refuses it before the program runs, and nothing
// is held while that runs.
func TestAProgramRunsOnlyForACommandThatMayBeMade(t *testing.T) {
	for name, row := range map[string]struct {
		before func(*Service, *world)
		code   string
	}{
		"closed":            {func(_ *Service, w *world) { w.closed = true }, codeTransition},
		"running":           {func(_ *Service, w *world) { w.running = true }, "CONNECTOR_STOP_REQUIRED"},
		"starting":          {func(_ *Service, w *world) { w.starting = true }, "CONNECTOR_STOP_REQUIRED"},
		"without a journal": {func(s *Service, _ *world) { s.deps.Records = nil }, codeUnavailable},
	} {
		s, w, p := running(t)
		row.before(s, w)
		if got := asks(t, s, selecting()); got.Status != Refused || got.Code != row.code || len(p.asked) != 0 || w.commanded != nil {
			t.Errorf("%s: %+v, asked %v", name, got, p.asked)
		}
	}
	s, _, p := running(t)
	if got := asks(t, s, selecting()); got.Status != Done || p.reserved || !slices.Equal(p.calls, []string{"report", "apply"}) {
		t.Fatalf("%+v %v", got, p.calls)
	}
	s, _, p = running(t)
	p.answer = capability.CodexChecked{Refused: "CODEX_HOST_NOT_CONFIGURED"}
	if got := asks(t, s, checking()); got.Status != Refused || got.Code != "CODEX_HOST_NOT_CONFIGURED" || got.Failed != "" {
		t.Fatalf("%+v", got)
	}
}

// The authority is free while the program runs, so another change is made.
func TestAnotherChangeIsMadeWhileTheProgramRuns(t *testing.T) {
	s, _, p := running(t)
	p.during = func() {
		if got := asks(t, s, adding()); got.Status != Done {
			t.Error(got.Status, got.Code)
		}
	}
	if got := asks(t, s, selecting()); got.Status != Done {
		t.Fatal(got.Status, got.Code)
	}
}

// What came while the program ran is seen once it ended.
func TestWhatCameDuringTheCheckIsSeenAfterIt(t *testing.T) {
	for name, row := range map[string]struct {
		during func(*testing.T, *Service, *world)
		code   string
		told   bool
	}{
		"a quit": {func(_ *testing.T, _ *Service, w *world) { w.closed = true }, codeTransition, false},
		"an update's hold": {func(t *testing.T, s *Service, _ *world) {
			held, err := s.Acquire(context.Background(), AcquireCommand{Update: true, Connection: t.Context()})
			if err != nil || held.Status != Done {
				t.Fatal(held, err)
			}
		}, codeTransition, true},
		"a connector": {func(_ *testing.T, _ *Service, w *world) { w.running = true }, "CONNECTOR_STOP_REQUIRED", true},
	} {
		s, w, p := running(t)
		p.during = func() { row.during(t, s, w) }
		got := asks(t, s, selecting())
		if got.Status != Refused || got.Code != row.code || got.Found != nil || slices.Contains(p.calls, "apply") || slices.Contains(p.calls, "report") != row.told {
			t.Errorf("%s: %+v %v", name, got, p.calls)
		}
	}
	s, w, p := running(t)
	p.fails = context.Canceled
	if _, err := s.Apply(context.Background(), selecting()); !errors.Is(err, context.Canceled) || w.commanded != nil {
		t.Fatal("a caller that left was answered", err)
	}
}

// Only a choice that is saved is the owner's write.
func TestOnlyAFoundCodexIsTheOwnersWrite(t *testing.T) {
	s, w, p := running(t)
	asks(t, s, selecting())
	if !slices.Equal(w.marked, []string{"announce", "apply"}) || len(w.commanded) != 2 {
		t.Fatal(w.marked, w.commanded)
	}
	s, w, p = running(t)
	p.answer = capability.CodexChecked{Failed: settings.CodexUnsafe}
	if asks(t, s, checking()); w.marked != nil || len(w.commanded) != 2 || !slices.Equal(p.calls, []string{"report", "apply"}) {
		t.Fatal(w.marked, w.commanded, p.calls)
	}
}

// A failure that says nothing about the settings is done without an admission. Any
// other is admitted and recorded, and its code is told whatever became of that.
func TestAFailedCheckIsAnsweredWithItsCode(t *testing.T) {
	for name, row := range map[string]struct {
		code      settings.CodexCode
		unchanged bool
		recorded  connector.RecordStatus
		status    Status
		asked     bool
	}{
		"stale":        {settings.CodexStale, false, connector.RecordDone, Done, false},
		"another file": {settings.CodexUnsafe, true, connector.RecordDone, Done, false},
		"the saved":    {settings.CodexUnsafe, false, connector.RecordDone, Done, true},
		"not recorded": {settings.CodexIncompatible, false, connector.RecordUnknown, Unknown, true},
	} {
		s, w, p := running(t)
		p.answer, p.unchanged, p.recorded = capability.CodexChecked{Failed: row.code}, row.unchanged, connector.Recorded{Status: row.recorded}
		got := asks(t, s, selecting())
		if got.Status != row.status || got.Failed != row.code || got.Found != nil || (len(w.commanded) == 2) != row.asked || slices.Contains(p.calls, "apply") != row.asked ||
			p.calls[0] != "report" {
			t.Errorf("%s: %+v %v", name, got, p.calls)
		}
	}
	// A found one that is not saved is not told as found.
	s, _, p := running(t)
	p.recorded = connector.Recorded{Status: connector.RecordUnknown, Code: "LOST"}
	if got := asks(t, s, selecting()); got.Status != Unknown || got.Code != "LOST" || got.Found != nil {
		t.Fatalf("%+v", got)
	}
}
