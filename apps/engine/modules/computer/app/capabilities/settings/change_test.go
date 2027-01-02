package settings

import (
	"slices"
	"strconv"
	"sync"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
)

func TestWhatAChangeIsRefusedFor(t *testing.T) {
	s, w := open(t, verified(t))
	stale := uint64(9)
	ruling := func(err error) settings.Change {
		return func(*document.Object) (*document.Object, error) { return nil, err }
	}
	same := keep.Rule
	moved := s.Change(t.Context(), request.Change{
		Edit:     same,
		Revision: &stale,
	})
	if moved.Status != Refused || moved.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || w.order() != "" {
		t.Fatal("revision moved", moved)
	}
	for name, row := range map[string]struct {
		command request.Change
		status  Status
		code    string
	}{
		"not held": {request.Change{
			Require: func(*document.Object) bool { return false },
			Edit:    same,
		}, Refused, "SETTINGS_INPUT_INVALID"},
		"the rule":      {request.Change{Rule: ruling(domain.ErrFolderMissing)}, Refused, "WORKSPACE_NOT_FOUND"},
		"no rule ruled": {request.Change{Rule: ruling(errPort)}, Refused, "SETTINGS_UNAVAILABLE"},
		"quit": {request.Change{
			Rule:   same,
			Closed: true,
		}, Refused, "AUTHORITY_CHANGE_IN_PROGRESS"},
		"not the answer": {request.Change{
			Rule:  same,
			Holds: func(_, _ *document.Object) bool { return false },
		}, Refused, "SETTINGS_UNAVAILABLE"},
		"no proof": {request.Change{
			Edit:      same,
			Finishing: true,
		}, Refused, "SETUP_INCOMPLETE"},
		"nothing to save": {request.Change{
			Rule:          same,
			SkipUnchanged: true,
		}, Done, ""},
	} {
		got := change(t, s, row.command)
		if got.Status != row.status || got.Code != row.code || w.order() != "" {
			t.Error(name, got.Status, got.Code)
		}
	}
	// A rule that changes nothing still writes, so that the invalidations run.
	outcome(t, change(t, s, request.Change{Rule: same}), Done, "")
	if w.order() != "save" {
		t.Fatal("not written")
	}
}

func TestAHostCheckHoldsTheWithdrawnSourceUntilItIsSaved(t *testing.T) {
	s, w, p, _ := choosing(t, verified(t))
	p.answer = lacking("/x/codex", chosenDigest)
	got := applies(t, pick(t, s, "/x/codex"))
	if got.Status != connector.RecordDone || got.Code != "" {
		t.Fatal(got)
	}
	if got.Document.Text("nativeHosts.codex.executablePath") != "/x/codex" || s.floor != 0 || w.order() != "save" {
		t.Fatal("host")
	}
}

// A Codex that proves less is refused by its own code, and a failed check of
// another file is none of the saved one: nothing is written or withdrawn.
func TestAProvenCodexStaysOverACheckOfAnotherFile(t *testing.T) {
	const now = "2026-10-04T10:00:00.000Z"
	saved, err := settings.RecordHost(provenCodex(t), now)(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	other := settings.Host{
		ExecutablePath:   "/y/codex",
		SelectedPath:     "/y/codex",
		ExecutableSHA256: hex("d"),
		Version:          "1.2.4",
		Protocol:         "codex-app-server/v2",
		SchemaSHA256:     hex("b"),
		BuildID:          hex("c"),
	}
	gone := other
	gone.MissingPath = "/x/codex"
	failed := request.Change{
		Rule:          settings.OfSavedHost("/y/codex", "/y/codex", settings.HostFailed("unreachable", "")),
		SkipUnchanged: true,
		Host:          true,
	}
	for name, row := range map[string]struct {
		by      func(*testing.T, *Capability, request.Change, ...stated) Outcome
		command request.Change
		status  Status
		code    string
		written bool
	}{
		"it proves less": {owned, request.Change{
			Rule: settings.RecordHost(other, now),
			Host: true,
		}, Refused, "CODEX_HOST_INCOMPATIBLE", false},
		"the saved file is gone": {owned, request.Change{
			Rule: settings.RecordHost(gone, now),
			Host: true,
		}, Done, "", true},
		"its check failed": {change, failed, Done, "", false},
		"the saved one's check did": {change, request.Change{
			Rule:          settings.HostFailed("unreachable", ""),
			SkipUnchanged: true,
			Host:          true,
		}, Done, "", true},
	} {
		s, w := open(t, saved)
		w.served = true
		got := row.by(t, s, row.command)
		if got.Status != row.status || got.Code != row.code || document.Same(w.file, saved) == row.written || s.floor != 0 {
			t.Error(name, got.Status, got.Code, w.order())
		}
		if !row.written && (w.order() != "" || !w.served || got.Withheld || !w.mark.held.None()) {
			t.Error(name, "touched what is served:", w.order(), got.Withheld)
		}
	}
}

// A first Codex is taken over settings that name none, a first run's too. Over a
// file that cannot be read none is: nobody can say what it proves.
func TestAFirstCodexIsNoneOverAnUnreadFile(t *testing.T) {
	p := &program{
		answer: lacking("/y/codex", otherDigest),
		let:    closed(),
	}
	p.answer.Version = "1.2.4"
	s, w := open(t, nil)
	s.deps.Codex, s.deps.BuildID = p, hex("c")
	if got := applies(t, pick(t, s, "/y/codex")); got.Status != connector.RecordDone || got.Code != "" {
		t.Fatal(got)
	}
	if w.file.Text("nativeHosts.codex.executablePath") != "/y/codex" {
		t.Fatal("not saved")
	}
	for name, unread := range map[string]func(*Capability, *world){
		"not read back": func(s *Capability, w *world) { s.unread, w.loads = true, 1 },
		"never read":    func(s *Capability, _ *world) { s.held, s.saved = nil, nil },
		"lost":          func(s *Capability, _ *world) { s.lose() },
	} {
		s, w := open(t, verified(t))
		s.deps.Codex, s.deps.BuildID = p, hex("c")
		checked := pick(t, s, "/y/codex")
		unread(s, w)
		w.asked = nil
		got := applies(t, checked)
		if got.Status != connector.RecordRefused || got.Code != "SETTINGS_READ_FAILED" || w.file.At("nativeHosts.codex") != nil {
			t.Error(name, got.Status, got.Code)
		}
	}
}

// What a change states beside the document is taken under its turn, before the
// publication of the change, and taken back where the change is not done.
func TestWhatAChangeStatesBesideIsKeptOnlyWhereItIsDone(t *testing.T) {
	s, w := open(t, verified(t))
	same := keep.Rule
	for name, row := range map[string]struct {
		command request.Change
		kept    bool
	}{
		"done": {request.Change{Edit: same}, true},
		"refused": {request.Change{
			Edit:    same,
			Require: func(*document.Object) bool { return false },
		}, false},
	} {
		order := []string{}
		beside := func() func() {
			if len(s.turn) != 1 {
				t.Error(name, "taken outside the turn")
			}
			order = append(order, "taken "+w.order())
			return func() { order = append(order, "undone") }
		}
		change(t, s, row.command, stated{beside: beside})
		want := []string{"taken "}
		if !row.kept {
			want = append(want, "undone")
		}
		if !slices.Equal(order, want) {
			t.Error(name, order)
		}
		w.order()
	}
}

// It is taken back under the same turn also where nobody knows what became of the
// change, and by a writer that was lost before it, for the owner and for Farol.
func TestWhatAChangeStatesBesideIsTakenBackOverALostWriter(t *testing.T) {
	for name, ask := range map[string]func(*testing.T, *Capability, request.Change, ...stated) Outcome{
		"farol": change,
		"owner": owned,
	} {
		s, w := open(t, verified(t))
		w.publish = errPort
		order := []string{}
		command := excluding("/a/b")
		also := stated{beside: func() func() {
			order = append(order, "taken")
			return func() {
				if len(s.turn) != 1 {
					t.Error(name, "taken back outside the turn")
				}
				order = append(order, "undone")
			}
		}}
		if got := ask(t, s, command, also); got.Status != Unknown {
			t.Fatal(name, got)
		}
		w.publish = nil
		if got := ask(t, s, command, also); got.Status == Done {
			t.Fatal(name, "a lost writer made a change", got)
		}
		if !slices.Equal(order, []string{"taken", "undone", "taken", "undone"}) {
			t.Error(name, order)
		}
		if w.served {
			t.Error(name, "a lost writer serves")
		}
	}
}

// Taking it back is a state of its own, shown once and after it is so: a reader
// that the change woke before that is told. A change that stated nothing, or is
// done, adds none.
func TestTakingBackWhatAChangeStatedIsShownOnce(t *testing.T) {
	refuse := func(*document.Object) bool { return false }
	same := keep.Rule
	for name, ask := range map[string]func(*testing.T, *Capability, request.Change, ...stated) Outcome{
		"farol": change,
		"owner": owned,
	} {
		s, w := open(t, verified(t))
		state := func() *Shown {
			shown := s.Snapshot(t.Context())
			return shown
		}
		var over uint64
		held := false
		beside := func() func() {
			held = true
			return func() { held, over = false, state().Sequence }
		}
		before := state().Sequence
		s.mu.Lock()
		woken := s.changed
		s.mu.Unlock()
		got := ask(t, s, request.Change{
			Edit:    same,
			Require: refuse,
		}, stated{beside: beside})
		if got.Status != Refused || held || over != before || got.Sequence != before+1 || state().Sequence != got.Sequence {
			t.Fatal(name, "refused", got.Status, before, over, got.Sequence, state().Sequence)
		}
		select {
		case <-woken:
		default:
			t.Fatal(name, "a waiting reader was not woken")
		}
		if got = ask(t, s, request.Change{
			Edit:    same,
			Require: refuse,
		}, stated{beside: func() func() { return nil }}); got.Status != Refused || got.Sequence != before+1 {
			t.Fatal(name, "nothing was stated", got.Status, got.Sequence)
		}
		// The change marks states itself before it is known to be lost.
		w.publish = errPort
		got = ask(t, s, excluding("/a/b"), stated{beside: beside})
		if got.Status != Unknown || held || over <= before+1 || got.Sequence <= over || state().Sequence != got.Sequence {
			t.Fatal(name, "unknown", got.Status, over, got.Sequence, state().Sequence)
		}
	}
}

// Each check a command asks for is kept: one never takes another's place.
func TestAdmissionKeepsTheDurableCheckOfASettlement(t *testing.T) {
	s, w := open(t, verified(t))
	w.file = w.file.With("revision", uint64(7))
	got := change(t, s, request.Change{
		Edit:   keep.Rule,
		Settle: true,
	})
	outcome(t, got, Refused, "SETTINGS_WRITE_FAILED")
	if !got.SourceChanged || w.order() != "" || w.file.Count("revision") != 7 {
		t.Fatal("a newer file was written over", got.SourceChanged)
	}
}

func TestProofKeepsTheAdmissionOfAFinish(t *testing.T) {
	s, w := open(t, verified(t))
	got := change(t, s, request.Change{
		Rule:      settings.Journey("verify", true),
		Finishing: true,
		Proof:     func(*document.Object) bool { return true },
		// The proof holds and the desktop's admission was closed.
		Closed: true,
	})
	outcome(t, got, Refused, "AUTHORITY_CHANGE_IN_PROGRESS")
	if w.order() != "" || got.Document.Flag("setup.journey.dismissed") {
		t.Fatal("written after the admission was closed")
	}
}

func TestAChangeIsOneRuleOrOneEdit(t *testing.T) {
	s, w := open(t, verified(t))
	same := keep.Rule
	for name, command := range map[string]request.Change{
		"both":    {Rule: same, Edit: same},
		"neither": {},
	} {
		got := change(t, s, command)
		if got.Status != Refused || got.Code != "SETTINGS_INPUT_INVALID" || w.order() != "" {
			t.Error(name, got.Status, got.Code)
		}
	}
}

func TestFinishProofExpiresBeforeReplacement(t *testing.T) {
	s, w := open(t, verified(t))
	before := w.file
	var checks []string
	writer := request.Change{
		Edit:      settings.Journey("verify", true),
		Finishing: true,
		Proof: func(*document.Object) bool {
			checks = append(checks, "proof")
			return len(checks) == 1
		},
	}
	got := s.Change(t.Context(), writer)
	if got.Status != Refused || got.Code != "SETUP_INCOMPLETE" ||
		!slices.Equal(checks, []string{"proof", "proof"}) || w.file != before || w.order() != "" {
		t.Fatal(got, checks, w.asked)
	}
}

func claudeSave(revision uint64, enabled bool, commands string) request.Asked {
	input := `{"enabled":` + strconv.FormatBool(enabled) + `,"folders":[{"workspaceId":"` + folderID + `","access":"read"}],"commands":"` + commands + `"}`
	return request.Asked{
		Kind:     "claude",
		Revision: &revision,
		Input:    []byte(input),
	}
}

func TestClaudeSaveOverOneRevision(t *testing.T) {
	saved := verified(t)
	file, err := settingsrepo.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.SaveDocument(repoport.SaveDocumentParams{Document: saved}); err != nil {
		t.Fatal(err)
	}
	s, w := open(t, saved)
	s.deps.Documents = file
	ctx := t.Context()
	revision := saved.Count("revision")
	unpinned := claudeSave(revision, true, "workspace")
	unpinned.Revision = nil
	outcome(t, s.Ask(ctx, unpinned), Refused, codeInvalid)
	command, err := unpinned.Command("")
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, s.Change(ctx, command), Refused, codeInvalid)
	outcome(t, s.Ask(ctx, request.Asked{
		Kind:     "claude",
		Revision: &revision,
		Input:    []byte(`{"enabled":true,"folders":[],"commands":"none"}`),
	}), Refused, "CLAUDE_FOLDER_REQUIRED")
	outcome(t, s.Ask(ctx, claudeSave(revision, true, "workspace")), Done, "")
	read := func() *document.Object {
		t.Helper()
		d, err := file.LoadDocument()
		if err != nil || d == nil {
			t.Fatal("readback", err)
		}
		return d
	}
	firstSave := read()
	if firstSave.Count("revision") != revision+1 || settings.Claude(firstSave).Generation != 2 {
		t.Fatal("first save")
	}
	outcome(t, s.Ask(ctx, claudeSave(revision+1, true, "workspace")), Done, "")
	outcome(t, s.Ask(ctx, claudeSave(revision, true, "none")), Refused, codeAuthority)
	if !document.Same(read(), firstSave) {
		t.Fatal("equal or stale save changed the file")
	}
	var group sync.WaitGroup
	results := make(chan Outcome, 2)
	disabled := claudeSave(revision+1, false, "workspace")
	for _, ask := range []request.Asked{disabled, claudeSave(revision+1, true, "none")} {
		group.Go(func() {
			results <- s.Ask(ctx, ask)
		})
	}
	group.Wait()
	a, b := <-results, <-results
	if b.Status == Done {
		a, b = b, a
	}
	outcome(t, a, Done, "")
	outcome(t, b, Refused, codeAuthority)
	last := read()
	if last.Count("revision") != revision+2 || settings.Claude(last).Generation != 3 || !document.Same(last, a.Document) {
		t.Fatal("two changes over one revision", w.order())
	}
}
