package authority

import (
	"context"
	"errors"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func asks(t *testing.T, s *Capability, command ApplyCommand) *ApplyResult {
	t.Helper()
	result, err := s.Apply(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// renaming is the owner's rename with its change of the settings.
func renaming() ApplyCommand {
	return ApplyCommand{
		Command: `{"kind":"computer.rename"}`,
		Change: &authority.Change{
			Kind:  "rename",
			Now:   "n",
			Input: []byte(`{"name":"a"}`),
		},
	}
}

func adding() ApplyCommand {
	return ApplyCommand{
		Command: `{"kind":"computer.add-workspace","selectionId":"s","access":"read"}`,
		Add: &authority.Addition{
			SelectionID: "s",
			Access:      "read",
		},
	}
}

func verifying() ApplyCommand {
	revision := uint64(7)
	return ApplyCommand{Command: `{"kind":"computer.verify-workspace","workspaceId":"w","expectedRevision":7}`,
		Verify: &authority.Verification{
			WorkspaceID: "w",
			Revision:    &revision,
		}}
}

func TestACommandCarriesWhatItsOwnersSaid(t *testing.T) {
	s, w := open(t)
	if lost := asks(t, s, renaming()); lost.Status != Unknown || lost.Code != "LOST" || lost.ConnectorStopped || !slices.Equal(w.commanded, []bool{false, true}) {
		t.Fatalf("%+v %v", lost, w.commanded)
	}
	added := asks(t, s, adding())
	if added.Status != Done || added.WorkspaceID != "folder" || added.Revision != 7 || added.Verified != nil || w.added[0].SelectionID != "s" || w.added[0].Access != "read" {
		t.Fatalf("%+v %+v", added, w.added)
	}
	verified := asks(t, s, verifying())
	if verified.Status != Done || verified.WorkspaceID != "" || verified.Verified == nil || !verified.Verified.WritableByOthers ||
		verified.Verified.Drift != "same" || *w.verified[0].Revision != 7 {
		t.Fatalf("%+v %+v", verified, w.verified)
	}
	// A drain says what it stopped, whatever became of the change.
	w.running = true
	drained := asks(t, s, ApplyCommand{Command: writable,
		Change: &authority.Change{
			Kind:  "access",
			Input: []byte(`{"workspaceId":"00000000-0000-4000-8000-000000000001","access":"write"}`),
		}})
	if drained.Status != Unknown || drained.Code != "LOST" || !drained.ConnectorStopped || !drained.SettingsStopped {
		t.Fatalf("%+v", drained)
	}
	w.running = false
	held := reservationOf(s).HoldStart(context.Background())
	if held == nil {
		t.Fatal("start refused")
	}
	defer held()
	if refused := asks(t, s, renaming()); refused.Status != Refused || refused.Code != codeTransition || refused.HeldBy != capabilityport.HolderStart {
		t.Fatalf("%+v", refused)
	}
}

// The folders' owner is told the facts as the change is made. Only a verification
// has another at the connector's slot, for an approval holds it itself.
func TestTheFactsOfAFolderCommandAreReadAsItIsMade(t *testing.T) {
	s, w := open(t)
	late := func() { w.busy = true }
	for _, row := range []struct {
		command    ApplyCommand
		connecting bool
	}{{adding(), false}, {verifying(), true}} {
		w.busy, w.facts = false, nil
		w.on["confirm"] = late
		if got := asks(t, s, row.command); got.Status != Done {
			t.Fatal(got.Status, got.Code)
		}
		if want := (folder.Facts{Connecting: row.connecting}); len(w.facts) != 1 || w.facts[0] != want {
			t.Fatalf("%+v", w.facts)
		}
	}
	// Without anybody at the slot a verification finds it free.
	w.busy, w.facts = false, nil
	if asks(t, s, verifying()); w.facts[0] != (folder.Facts{}) {
		t.Fatalf("%+v", w.facts)
	}
}

// A change of the settings is announced by the one who knows it, and no other.
func TestOnlyAChangeOfTheSettingsIsAnnounced(t *testing.T) {
	s, w := open(t)
	asks(t, s, adding())
	asks(t, s, verifying())
	if len(w.announced) != 0 {
		t.Fatal(w.announced)
	}
	w.failures["confirm"] = true
	if got := asks(t, s, renaming()); got.Status != Unknown || !slices.Equal(w.announced, []string{"rename", "retracted"}) {
		t.Fatal(got.Status, w.announced)
	}
}

// Only what the owner writes himself carries his mark, as it is announced and as it
// is made.
func TestOnlyTheOwnersWriteCarriesHisMark(t *testing.T) {
	for name, row := range map[string]struct {
		command ApplyCommand
		marked  []string
	}{
		"a rename":       {renaming(), []string{"announce rename", "apply rename"}},
		"an approval":    {adding(), []string{"add"}},
		"a verification": {verifying(), nil},
	} {
		s, w := open(t)
		asks(t, s, row.command)
		if !slices.Equal(w.marked, row.marked) || len(w.commanded) != 2 {
			t.Error(name, w.marked, w.commanded)
		}
	}
}

func TestAChangeReachesTheOwnerOfTheSettingsAsAsked(t *testing.T) {
	s, w := open(t)
	command, revision := renaming(), uint64(7)
	command.Change.Revision = &revision
	asks(t, s, command)
	if len(w.changes) != 1 || w.changes[0].Kind != "rename" || *w.changes[0].Revision != 7 {
		t.Fatalf("%+v", w.changes)
	}
	named, err := w.changes[0].Decided()(w.saved)
	if err != nil || named.Text("computer.name") != "a" {
		t.Fatal(err)
	}
}

// A folder command and what is asked beside it name the same folder, right and
// revision, and each says what the other leaves out.
func TestAFolderCommandIsMadeAsItsCommandNamesIt(t *testing.T) {
	picked, seven, eight, none := &authority.Picked{Answer: "picked"}, uint64(7), uint64(8), uint64(0)
	add := func(members string, add authority.Addition) ApplyCommand {
		return ApplyCommand{
			Command: `{"kind":"computer.add-workspace"` + members + `}`,
			Add:     &add,
		}
	}
	verify := func(members string, verify authority.Verification) ApplyCommand {
		verify.WorkspaceID = "w"
		return ApplyCommand{
			Command: `{"kind":"computer.verify-workspace","workspaceId":"w"` + members + `}`,
			Verify:  &verify,
		}
	}
	s, w := open(t)
	for _, row := range []struct {
		command ApplyCommand
		made    bool
	}{
		{add(`,"selectionId":"s"`, authority.Addition{SelectionID: "s"}), true},
		{add(`,"access":"write"`, authority.Addition{
			Picked: picked,
			Access: "write",
		}), true},
		// Reading is what an approval gives where it names no right.
		{add(``, authority.Addition{
			Picked: picked,
			Access: "read",
		}), true},
		{add(`,"access":"read"`, authority.Addition{Picked: picked}), true},
		{add(`,"selectionId":"s"`, authority.Addition{SelectionID: "other"}), false},
		{add(`,"selectionId":"s"`, authority.Addition{Picked: picked}), false},
		{add(`,"selectionId":"s"`, authority.Addition{
			SelectionID: "s",
			Picked:      picked,
		}), false},
		{add(``, authority.Addition{SelectionID: "s"}), false},
		{add(``, authority.Addition{}), false},
		{add(``, authority.Addition{
			Picked: picked,
			Access: "write",
		}), false},
		{add(`,"access":"write"`, authority.Addition{Picked: picked}), false},
		{verify(``, authority.Verification{Runtime: "r"}), true},
		{verify(`,"checkId":"c","expectedRevision":7`, authority.Verification{
			CheckID:  "c",
			Revision: &seven,
		}), true},
		{verify(`,"checkId":"c"`, authority.Verification{}), false},
		{verify(`,"checkId":"c"`, authority.Verification{CheckID: "d"}), false},
		{verify(``, authority.Verification{CheckID: "c"}), false},
		{verify(`,"expectedRevision":7`, authority.Verification{}), false},
		{verify(`,"expectedRevision":7`, authority.Verification{Revision: &eight}), false},
		{verify(`,"expectedRevision":"7"`, authority.Verification{Revision: &none}), false},
		{verify(``, authority.Verification{Revision: &seven}), false},
		{verify(`,"confirms":{}`, authority.Verification{}), false},
		{verify(``, authority.Verification{Confirms: &authority.RootIdentity{}}), false},
	} {
		w.commanded, w.added, w.verified = nil, nil, nil
		got := asks(t, s, row.command)
		if row.made {
			if got.Status != Done || len(w.added)+len(w.verified) != 1 {
				t.Error(row.command.Command, got.Status, got.Code)
			}
			continue
		}
		if got.Status != Refused || got.Code != codeInput || w.commanded != nil || w.added != nil || w.verified != nil {
			t.Error(row.command.Command, got.Status, got.Code)
		}
	}
}

func TestAChangeThatIsNotItsCommandAsksNobody(t *testing.T) {
	change := func(command, kind, input string) ApplyCommand {
		return ApplyCommand{
			Command: command,
			Change: &authority.Change{
				Kind:  kind,
				Now:   "n",
				Input: []byte(input),
			},
		}
	}
	both := adding()
	both.Verify = verifying().Verify
	s, w := open(t)
	for _, command := range []ApplyCommand{
		{Command: `{"kind":"computer.add-workspace","access":"read"}`, Add: &authority.Addition{Access: "write"}},
		{Command: `{"kind":"computer.rename"}`, Add: &authority.Addition{}},
		{
			Command: `{"kind":"computer.verify-workspace","workspaceId":"w"}`,
			Verify:  &authority.Verification{WorkspaceID: "v"},
		},
		change(`{"kind":"computer.update-git-history","workspaceId":"w","approved":false}`, "history", `{"workspaceId":"w","approved":true}`),
		change(`{"kind":"computer.update-commands"}`, "commands", `{"commands":"verification"}`),
		change(`{"kind":"computer.update-git-history","workspaceId":"w"}`, "history", `{"workspaceId":"w","approved":false}`),
		change(`{`, "rename", `{}`),
		change(`["computer.rename"]`, "rename", `{}`),
		change(`{"kind":"computer.rename"}`, "rename", `[`),
		change(`{"kind":"computer.rename"}`, "access", `{}`),
		change(`{"kind":"computer.rename"}`, "rename", `{"surname":"a"}`),
		{Command: `{"kind":"computer.rename"}`},
		both,
	} {
		// An unreadable one is told as such also while a desktop quits.
		for _, w.closed = range []bool{false, true} {
			if got := asks(t, s, command); got.Status != Refused || got.Code != codeInput {
				t.Fatal(command.Command, got.Status, got.Code)
			}
		}
	}
	w.closed = true
	if closed := asks(t, s, renaming()); closed.Status != Refused || closed.Code != codeTransition ||
		w.commanded != nil || w.added != nil || w.verified != nil || w.asked != nil || w.announced != nil {
		t.Fatal(closed.Status, closed.Code, w.commanded, w.asked)
	}
}

// The end of a command is told also where its change failed, and nothing that a
// failed owner of the folders said is answered.
func TestACommandWhoseChangeFailsIsUnknownAndOver(t *testing.T) {
	for _, command := range []ApplyCommand{renaming(), adding(), verifying()} {
		s, w := open(t)
		w.fails = errPort
		got := asks(t, s, command)
		if got.Status != Unknown || got.Code != codeWrite || got.WorkspaceID != "" || got.Verified != nil || !slices.Equal(w.commanded, []bool{false, true}) {
			t.Fatalf("%s: %+v %v", command.Command, got, w.commanded)
		}
	}
}

// program is the check of a Codex: what it answers, and what comes while it runs.
type program struct {
	w      *world
	answer capabilityport.CodexChecked
	fails  error
	during func()
	// unchanged: a failure that says nothing about the settings.
	unchanged bool
	recorded  connector.Recorded
	asked     []settings.CodexChoice
	calls     []string
	reserved  bool
}

func (p *program) Check(_ context.Context, choice settings.CodexChoice) (capabilityport.CodexChecked, error) {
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
	if out.Failed == domain.CodexStale {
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
func running(t *testing.T) (*Capability, *world, *program) {
	t.Helper()
	s, w := open(t)
	p := &program{
		w:        w,
		answer:   capabilityport.CodexChecked{Found: &settings.Checked{Version: "1.2.3"}},
		recorded: connector.Recorded{Status: connector.RecordDone},
	}
	s.deps.Codex = p
	return s, w, p
}

func selecting() ApplyCommand {
	return ApplyCommand{
		Command: `{"kind":"host.select-codex"}`,
		Codex:   &settings.CodexChoice{Path: "/c"},
	}
}

func checking() ApplyCommand {
	return ApplyCommand{
		Command: `{"kind":"host.verify-codex"}`,
		Codex:   &settings.CodexChoice{},
	}
}

// The three commands name their file each in its own way, and any other combination
// is refused before a program runs.
func TestACheckOfACodexIsAskedAsItsCommandNamesIt(t *testing.T) {
	file := &settings.Codex{
		ExecutablePath:   "/d",
		ExecutableSHA256: "x",
	}
	ask := func(kind, path string, expected *settings.Codex) ApplyCommand {
		return ApplyCommand{
			Command: kind,
			Codex: &settings.CodexChoice{
				Path:     path,
				Expected: expected,
			},
		}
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
		"verify":                   {ask(verify, "", nil), true},
		"select":                   {ask(chosen, "/c", nil), true},
		"offered":                  {ask(offered, "/c", file), true},
		"verify with a path":       {ask(verify, "/c", nil), false},
		"verify with a file":       {ask(verify, "", file), false},
		"select nothing":           {ask(chosen, "", nil), false},
		"select with a file":       {ask(chosen, "/c", file), false},
		"offered without a file":   {ask(offered, "/c", nil), false},
		"offered nothing":          {ask(offered, "", file), false},
		"offered another path":     {ask(offered, "/e", file), false},
		"offered without a digest": {ask(offered, "/c", &settings.Codex{ExecutablePath: "/d"}), false},
		"offered without its path": {ask(offered, "/c", &settings.Codex{ExecutableSHA256: "x"}), false},
		"another command":          {ask(`{"kind":"host.clear-codex"}`, "/c", nil), false},
		"no command":               {ask(`[]`, "/c", nil), false},
		"no JSON":                  {ask(`{`, "/c", nil), false},
		"with a change":            {with(func(c *ApplyCommand) { c.Change = renaming().Change }), false},
		"with an approval":         {with(func(c *ApplyCommand) { c.Add = adding().Add }), false},
		"with a verification":      {with(func(c *ApplyCommand) { c.Verify = verifying().Verify }), false},
		"a command without one":    {ApplyCommand{Command: chosen}, false},
		"a record of the desktop": {ApplyCommand{
			Command: chosen,
			Change: &authority.Change{
				Kind:  "codexHost",
				Input: []byte(`{}`),
			},
		}, false},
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
		before func(*Capability, *world)
		code   string
	}{
		"closed":            {func(_ *Capability, w *world) { w.closed = true }, codeTransition},
		"running":           {func(_ *Capability, w *world) { w.running = true }, "CONNECTOR_STOP_REQUIRED"},
		"starting":          {func(_ *Capability, w *world) { w.starting = true }, "CONNECTOR_STOP_REQUIRED"},
		"without a journal": {func(s *Capability, _ *world) { s.deps.Records = nil }, codeUnavailable},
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
	p.answer = capabilityport.CodexChecked{Refused: "CODEX_HOST_NOT_CONFIGURED"}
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
		during func(*testing.T, *Capability, *world)
		code   string
		told   bool
	}{
		"a quit":      {func(_ *testing.T, _ *Capability, w *world) { w.closed = true }, codeTransition, false},
		"a connector": {func(_ *testing.T, _ *Capability, w *world) { w.running = true }, "CONNECTOR_STOP_REQUIRED", true},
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
	p.answer = capabilityport.CodexChecked{Failed: domain.CodexUnsafe}
	if asks(t, s, checking()); w.marked != nil || len(w.commanded) != 2 || !slices.Equal(p.calls, []string{"report", "apply"}) {
		t.Fatal(w.marked, w.commanded, p.calls)
	}
}

// A failure that says nothing about the settings is done without an admission. Any
// other is admitted and recorded, and its code is told whatever became of that.
func TestAFailedCheckIsAnsweredWithItsCode(t *testing.T) {
	for name, row := range map[string]struct {
		code      domain.CodexCode
		unchanged bool
		recorded  connector.RecordStatus
		status    Status
		asked     bool
	}{
		"stale":        {domain.CodexStale, false, connector.RecordDone, Done, false},
		"another file": {domain.CodexUnsafe, true, connector.RecordDone, Done, false},
		"the saved":    {domain.CodexUnsafe, false, connector.RecordDone, Done, true},
		"not recorded": {domain.CodexIncompatible, false, connector.RecordUnknown, Unknown, true},
	} {
		s, w, p := running(t)
		p.answer, p.unchanged, p.recorded = capabilityport.CodexChecked{Failed: row.code}, row.unchanged, connector.Recorded{Status: row.recorded}
		got := asks(t, s, selecting())
		if got.Status != row.status || got.Failed != row.code || got.Found != nil || (len(w.commanded) == 2) != row.asked || slices.Contains(p.calls, "apply") != row.asked ||
			p.calls[0] != "report" {
			t.Errorf("%s: %+v %v", name, got, p.calls)
		}
	}
	// A found one that is not saved is not told as found.
	s, _, p := running(t)
	p.recorded = connector.Recorded{
		Status: connector.RecordUnknown,
		Code:   "LOST",
	}
	if got := asks(t, s, selecting()); got.Status != Unknown || got.Code != "LOST" || got.Found != nil {
		t.Fatalf("%+v", got)
	}
}
