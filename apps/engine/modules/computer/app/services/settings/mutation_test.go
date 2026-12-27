package settings

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestWhatAChangeIsRefusedFor(t *testing.T) {
	s, w := open(t, verified(t))
	stale := uint64(9)
	ruling := func(err error) rules.Change {
		return func(*document.Object) (*document.Object, error) { return nil, err }
	}
	same := func(d *document.Object) (*document.Object, error) { return d, nil }
	for name, row := range map[string]struct {
		command ChangeCommand
		status  Status
		code    string
	}{
		"revision moved":  {ChangeCommand{Revision: &stale, Edit: same}, Refused, "AUTHORITY_CHANGE_IN_PROGRESS"},
		"not held":        {ChangeCommand{Require: func(*document.Object) bool { return false }, Edit: same}, Refused, "SETTINGS_INPUT_INVALID"},
		"the rule":        {ChangeCommand{Rule: ruling(rules.FolderMissing)}, Refused, "WORKSPACE_NOT_FOUND"},
		"no rule ruled":   {ChangeCommand{Rule: ruling(errPort)}, Refused, "SETTINGS_UNAVAILABLE"},
		"quit":            {ChangeCommand{Rule: same, Admit: func() bool { return false }}, Refused, "AUTHORITY_CHANGE_IN_PROGRESS"},
		"not the answer":  {ChangeCommand{Rule: same, Holds: func(_, _ *document.Object) bool { return false }}, Refused, "SETTINGS_UNAVAILABLE"},
		"no proof":        {ChangeCommand{Edit: same, Finishing: true}, Refused, "SETUP_INCOMPLETE"},
		"nothing to save": {ChangeCommand{Rule: same, SkipUnchanged: true}, Done, ""},
	} {
		got := change(t, s, row.command)
		if got.Status != row.status || got.Code != row.code || w.order() != "" {
			t.Error(name, got.Status, got.Code)
		}
	}
	// A rule that changes nothing still writes, so that the invalidations run.
	outcome(t, change(t, s, ChangeCommand{Rule: same}), Done, "")
	if w.order() != "save" {
		t.Fatal("not written")
	}
}

func TestAHostCheckHoldsTheWithdrawnSourceUntilItIsSaved(t *testing.T) {
	s, w := open(t, verified(t))
	host := rules.Host{ExecutablePath: "/x/codex", ExecutableSHA256: hex("a"), Version: "1.2.3",
		Protocol: "codex-app-server/v2", SchemaSHA256: hex("b"), BuildID: hex("c")}
	got := change(t, s, ChangeCommand{Edit: rules.RecordHost(host, "2026-10-04T09:00:00.000Z"), Host: true})
	outcome(t, got, Done, "")
	if got.Document.Text("nativeHosts.codex.executablePath") != "/x/codex" || s.floor != 0 || w.order() != "save" {
		t.Fatal("host")
	}
}

// A Codex that proves less is refused by its own code, and a failed check of
// another file is none of the saved one: nothing is written or withdrawn.
func TestAProvenCodexStaysOverACheckOfAnotherFile(t *testing.T) {
	const now = "2026-10-04T10:00:00.000Z"
	saved, err := rules.RecordHost(provenCodex(t), now)(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	other := rules.Host{ExecutablePath: "/y/codex", SelectedPath: "/y/codex", ExecutableSHA256: hex("d"), Version: "1.2.4",
		Protocol: "codex-app-server/v2", SchemaSHA256: hex("b"), BuildID: hex("c")}
	gone := other
	gone.MissingPath = "/x/codex"
	failed := ChangeCommand{Rule: rules.OfSavedHost("/y/codex", "/y/codex", rules.HostFailed("unreachable", "")), SkipUnchanged: true, Host: true}
	for name, row := range map[string]struct {
		by      func(*testing.T, *Service, ChangeCommand) Outcome
		command ChangeCommand
		status  Status
		code    string
		written bool
	}{
		"it proves less":            {owned, ChangeCommand{Rule: rules.RecordHost(other, now), Host: true}, Refused, "CODEX_HOST_INCOMPATIBLE", false},
		"the saved file is gone":    {owned, ChangeCommand{Rule: rules.RecordHost(gone, now), Host: true}, Done, "", true},
		"its check failed":          {change, failed, Done, "", false},
		"the saved one's check did": {change, ChangeCommand{Rule: rules.HostFailed("unreachable", ""), SkipUnchanged: true, Host: true}, Done, "", true},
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

// A host change that was not saved hides in memory what the file still proves.
// The proven Codex is judged as the file has it.
func TestAProvenCodexStaysWhereAFailedSaveHidIt(t *testing.T) {
	const now = "2026-10-04T10:00:00.000Z"
	saved, err := rules.RecordHost(provenCodex(t), now)(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	other := rules.Host{ExecutablePath: "/y/codex", SelectedPath: "/y/codex", ExecutableSHA256: hex("d"), Version: "1.2.4",
		Protocol: "codex-app-server/v2", SchemaSHA256: hex("b"), BuildID: hex("c")}
	gone := other
	gone.MissingPath = "/x/codex"
	choose := func(host rules.Host) ChangeCommand {
		return ChangeCommand{Rule: rules.RecordHost(host, now), Saved: host.Replaces, Host: true}
	}
	s, w := open(t, saved)
	w.save = errPort
	failed := owned(t, s, choose(gone))
	if failed.Status == Done || s.floor == 0 || failed.Document.At("nativeHosts.codex.taskSource") != nil || !document.Same(w.file, saved) {
		t.Fatal("the failed save hides nothing", failed.Status, failed.Code, s.floor)
	}
	w.save, w.asked = nil, nil
	outcome(t, owned(t, s, choose(other)), Refused, "CODEX_HOST_INCOMPATIBLE")
	if !document.Same(w.file, saved) || w.order() != "" {
		t.Fatal("the file was written", w.order())
	}
	outcome(t, owned(t, s, choose(gone)), Done, "")
	if w.file.Text("nativeHosts.codex.executablePath") != "/y/codex" {
		t.Fatal("a Codex that is gone was kept")
	}
}

// A first Codex is taken over settings that name none, a first run's too. Over a
// file that cannot be read none is: nobody can say what it proves.
func TestAFirstCodexIsNoneOverAnUnreadFile(t *testing.T) {
	first := rules.Host{ExecutablePath: "/y/codex", SelectedPath: "/y/codex", ExecutableSHA256: hex("d"), Version: "1.2.4",
		Protocol: "codex-app-server/v2", SchemaSHA256: hex("b"), BuildID: hex("c")}
	command := ChangeCommand{Rule: rules.RecordHost(first, "2026-10-04T10:00:00.000Z"), Saved: first.Replaces, Host: true}
	s, w := open(t, nil)
	outcome(t, change(t, s, command), Done, "")
	if w.file.Text("nativeHosts.codex.executablePath") != "/y/codex" {
		t.Fatal("not saved")
	}
	for name, unread := range map[string]func(*Service, *world){
		"not read back": func(s *Service, w *world) { s.unread, w.loads = true, 1 },
		"never read":    func(s *Service, _ *world) { s.held, s.saved = nil, nil },
		"lost":          func(s *Service, _ *world) { s.lose() },
	} {
		s, w := open(t, verified(t))
		unread(s, w)
		w.asked = nil
		got := change(t, s, command)
		if got.Status != Refused || got.Code != "SETTINGS_READ_FAILED" || w.file.At("nativeHosts.codex") != nil {
			t.Error(name, got.Status, got.Code)
		}
	}
}

func hex(c string) string {
	out := ""
	for range 64 {
		out += c
	}
	return out
}

func TestRouteClearAndRelease(t *testing.T) {
	s, w := open(t, verified(t))
	ctx := context.Background()
	routed, err := s.Route(ctx, RouteCommand{Route: document.New(), Now: "2026-10-04T09:00:00.000Z"})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, routed.Outcome, Refused, "SETTINGS_INPUT_INVALID")
	w.ready = true
	if routed, err = s.Route(ctx, RouteCommand{Route: document.New(), Now: "2026-10-04T09:00:00.000Z"}); err != nil {
		t.Fatal(err)
	}
	outcome(t, routed.Outcome, Refused, "SETTINGS_INPUT_INVALID")
	cleared, err := s.Clear(ctx, ClearCommand{OperationID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, cleared.Outcome, Refused, "WORKSPACE_MUTATION_NOT_PENDING")
	released, err := s.Release(ctx, ReleaseCommand{OperationID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, released.Outcome, Done, "")
	if w.order() != "" {
		t.Fatal("nothing to do")
	}
}

// A superseding change moves the revision also where it changes nothing, so
// that what was decided before it is refused. Elsewhere it adds no step.
func TestASupersedingChangeMovesTheRevision(t *testing.T) {
	s, w := open(t, verified(t))
	w.ready = true
	before := w.file
	over := before.Count("revision")
	clear := ChangeCommand{Edit: rules.ClearRoute, Supersedes: true}
	outcome(t, change(t, s, clear), Done, "")
	if w.file.Count("revision") != over+1 || !document.Same(w.file.With("revision", over), before) {
		t.Fatal("without a route: ", string(document.Compact(w.file)))
	}
	routed, err := s.Route(context.Background(), RouteCommand{Route: document.New(), Revision: &over, Now: "2026-10-04T09:00:00.000Z"})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, routed.Outcome, Refused, "SETTINGS_INPUT_INVALID")
	if w.file.At("nativeHosts.taskRoute") != nil {
		t.Fatal("an approval from before the clear was saved")
	}
	s, w = open(t, verified(t).With("nativeHosts.taskRoute", document.New()))
	over = w.file.Count("revision")
	outcome(t, change(t, s, clear), Done, "")
	if w.file.Count("revision") != over+1 || w.file.At("nativeHosts.taskRoute") != nil {
		t.Fatal("with a route: ", string(document.Compact(w.file)))
	}
}

func TestAHoldEndsAfterItsCallerHasGone(t *testing.T) {
	s, w := open(t, verified(t))
	s.leases["x"] = w
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	answer(t)(s.Release(gone, ReleaseCommand{OperationID: "x"}))
	if w.order() != "release" {
		t.Fatal("still held")
	}
}

// A completed edit's release waits behind no other change: its caller would
// read the answer as lost.
func TestAHoldEndsWhileAnotherChangeHasTheTurn(t *testing.T) {
	s, w := open(t, verified(t))
	s.leases["x"] = w
	s.turn.lock()
	defer s.turn.unlock()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		bounded, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		_, _ = s.Release(bounded, ReleaseCommand{OperationID: "x"})
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the release waits for the turn")
	}
	if w.order() != "release" {
		t.Fatal("still held")
	}
}

// What a change states beside the document is taken under its turn, before the
// publication of the change, and taken back where the change is not done.
func TestWhatAChangeStatesBesideIsKeptOnlyWhereItIsDone(t *testing.T) {
	s, w := open(t, verified(t))
	same := func(d *document.Object) (*document.Object, error) { return d, nil }
	for name, row := range map[string]struct {
		command ChangeCommand
		kept    bool
	}{
		"done":    {ChangeCommand{Edit: same}, true},
		"refused": {ChangeCommand{Edit: same, Require: func(*document.Object) bool { return false }}, false},
	} {
		order := []string{}
		row.command.Beside = func() func() {
			if len(s.turn) != 1 {
				t.Error(name, "taken outside the turn")
			}
			order = append(order, "taken "+w.order())
			return func() { order = append(order, "undone") }
		}
		change(t, s, row.command)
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
	for name, ask := range map[string]func(*testing.T, *Service, ChangeCommand) Outcome{"farol": change, "owner": owned} {
		s, w := open(t, verified(t))
		w.publish = errPort
		order := []string{}
		command := ChangeCommand{Edit: narrow, Beside: func() func() {
			order = append(order, "taken")
			return func() {
				if len(s.turn) != 1 {
					t.Error(name, "taken back outside the turn")
				}
				order = append(order, "undone")
			}
		}}
		if got := ask(t, s, command); got.Status != Unknown {
			t.Fatal(name, got)
		}
		w.publish = nil
		if got := ask(t, s, command); got.Status == Done {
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
	same := func(d *document.Object) (*document.Object, error) { return d, nil }
	for name, ask := range map[string]func(*testing.T, *Service, ChangeCommand) Outcome{"farol": change, "owner": owned} {
		s, w := open(t, verified(t))
		state := func() *SnapshotResult {
			shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
			if err != nil {
				t.Fatal(err)
			}
			return shown
		}
		var over uint64
		stated := false
		beside := func() func() {
			stated = true
			return func() { stated, over = false, state().Sequence }
		}
		before := state().Sequence
		s.mu.lock()
		woken := s.changed
		s.mu.unlock()
		got := ask(t, s, ChangeCommand{Edit: same, Require: refuse, Beside: beside})
		if got.Status != Refused || stated || over != before || got.Sequence != before+1 || state().Sequence != got.Sequence {
			t.Fatal(name, "refused", got.Status, before, over, got.Sequence, state().Sequence)
		}
		select {
		case <-woken:
		default:
			t.Fatal(name, "a waiting reader was not woken")
		}
		if got = ask(t, s, ChangeCommand{Edit: same, Require: refuse, Beside: func() func() { return nil }}); got.Status != Refused || got.Sequence != before+1 {
			t.Fatal(name, "nothing was stated", got.Status, got.Sequence)
		}
		// The change marks states itself before it is known to be lost.
		w.publish = errPort
		got = ask(t, s, ChangeCommand{Edit: narrow, Beside: beside})
		if got.Status != Unknown || stated || over <= before+1 || got.Sequence <= over || state().Sequence != got.Sequence {
			t.Fatal(name, "unknown", got.Status, over, got.Sequence, state().Sequence)
		}
	}
}

// Each check a command asks for is kept: one never takes another's place.
func TestAdmissionKeepsTheDurableCheckOfASettlement(t *testing.T) {
	s, w := open(t, verified(t))
	w.file = w.file.With("revision", uint64(7))
	got := change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) { return d, nil },
		Settle: true, Admit: func() bool { return true }})
	outcome(t, got, Refused, "SETTINGS_WRITE_FAILED")
	if !got.SourceChanged || w.order() != "" || w.file.Count("revision") != 7 {
		t.Fatal("a newer file was written over", got.SourceChanged)
	}
}

func TestProofKeepsTheAdmissionOfAFinish(t *testing.T) {
	s, w := open(t, verified(t))
	asked := 0
	got := change(t, s, ChangeCommand{
		Edit:      rules.Journey("verify", true),
		Finishing: true, Proof: func(*document.Object) bool { return true },
		// Admitted when the write began, revoked before the replacement.
		Admit: func() bool { asked++; return asked < 2 },
	})
	outcome(t, got, Refused, "SETTINGS_WRITE_FAILED")
	if w.order() != "" || got.Document.Flag("setup.journey.dismissed") {
		t.Fatal("written after the admission was revoked", asked)
	}
}

func TestAChangeIsOneRuleOrOneEdit(t *testing.T) {
	s, w := open(t, verified(t))
	same := func(d *document.Object) (*document.Object, error) { return d, nil }
	for name, command := range map[string]ChangeCommand{"both": {Rule: same, Edit: same}, "neither": {}} {
		got := change(t, s, command)
		if got.Status != Refused || got.Code != "SETTINGS_INPUT_INVALID" || w.order() != "" {
			t.Error(name, got.Status, got.Code)
		}
	}
}
