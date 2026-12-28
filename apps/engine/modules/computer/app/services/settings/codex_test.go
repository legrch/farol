package settings

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const unavailable = "CODEX_HOST_HANDOFF_UNAVAILABLE"

// handing is found with a proven handoff and message.
func handing(path, digest string) settings.Checked {
	checked := found(path, digest)
	checked.Handoff = settings.Proof{BaseSchemaSHA256: checked.SchemaSHA256, SchemaSHA256: strings.Repeat("e", 64)}
	checked.Followup = settings.Proof{Code: "CODEX_HOST_FOLLOWUP_UNAVAILABLE"}
	checked.Controls = *measuredOf(digest, true)
	return checked
}

// lacking is found without a handoff.
func lacking(path, digest string) settings.Checked {
	checked := found(path, digest)
	checked.Handoff, checked.Followup = settings.Proof{Code: unavailable}, settings.Proof{Code: unavailable}
	return checked
}

// places are the looks at the disk: gone are the paths without a file, links where
// others lead.
type places struct {
	gone  []string
	links map[string]string
	asked []string
}

func (p *places) Missing(_ context.Context, path string) bool {
	p.asked = append(p.asked, "missing "+path)
	return slices.Contains(p.gone, path)
}

func (p *places) Canonical(_ context.Context, path string) string {
	p.asked = append(p.asked, "canonical "+path)
	return p.links[path]
}

// choosing is a service whose check of a Codex answers what p says, at once.
func choosing(t *testing.T, saved *document.Object) (*Service, *world, *program, *places) {
	t.Helper()
	s, w := open(t, saved)
	p, at := &program{let: make(chan struct{})}, &places{}
	close(p.let)
	s.deps.Codex, s.deps.CodexFiles, s.deps.BuildID = p, at, strings.Repeat("c", 64)
	return s, w, p, at
}

func pick(t *testing.T, s *Service, path string) capability.CodexChecked {
	t.Helper()
	checked, err := Codexes{Settings: s}.Check(t.Context(), capability.CodexChoice{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return checked
}

func applies(t *testing.T, checked capability.CodexChecked) capability.Recorded {
	t.Helper()
	recorded, err := checked.Apply(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return recorded
}

func saves(t *testing.T, checked capability.CodexChecked) *document.Object {
	t.Helper()
	recorded := applies(t, checked)
	if recorded.Status != capability.RecordDone {
		t.Fatal(recorded.Status, recorded.Code)
	}
	return recorded.Document
}

func TestAPickedCodexIsSavedWithWhatItProves(t *testing.T) {
	s, _, p, at := choosing(t, verified(t))
	p.answer = handing("/x/codex", chosenDigest)
	checked := pick(t, s, "/link")
	if p.asked.Path != "/link" || p.asked.Expected != nil || checked.Found == nil || checked.Failed != "" || checked.Unchanged != nil || provenOf(t, s) != nil {
		t.Fatalf("%+v, asked %+v", checked, p.asked)
	}
	next := saves(t, checked)
	if next.Text("nativeHosts.codex.executablePath") != "/x/codex" || next.Text("nativeHosts.codex.taskSource.evidence.handoff.status") != "supported" ||
		next.Text("nativeHosts.codex.localVerification.buildId") != s.deps.BuildID {
		t.Fatalf("%s", document.Compact(next.At("nativeHosts")))
	}
	if held := provenOf(t, s); held == nil || held.Message == nil {
		t.Fatal("the controls are not held", held)
	}
	// A volume that hangs may not hold a proven one back.
	if len(at.asked) != 0 {
		t.Fatal("looked", at.asked)
	}
	expected := &settings.Codex{ExecutablePath: "/x/codex", ExecutableSHA256: chosenDigest}
	if _, err := (Codexes{Settings: s}).Check(t.Context(), capability.CodexChoice{Path: "/x/codex", Expected: expected}); err != nil || p.asked.Expected != expected {
		t.Fatal("the offered file was not named", err)
	}
}

// The program may take as long as it likes: a change of the settings waits for
// none of it, and what it saved meanwhile stays.
func TestNothingIsHeldWhileTheProgramRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, p, _ := choosing(t, verified(t))
		p.answer, p.let = handing("/x/codex", chosenDigest), make(chan struct{})
		s.deps.Publication = func(context.Context) (func(), string) { return func() {}, "" }
		over := make(chan capability.CodexChecked)
		go func() { over <- pick(t, s, "/x/codex") }()
		synctest.Wait()
		if p.runs.Load() != 1 || !p.bounded || w.order() != "" {
			t.Fatal("not running", p.runs.Load())
		}
		made := change(t, s, ChangeCommand{Rule: settings.Change(func(d *document.Object) (*document.Object, error) {
			return d.With("computer.name", "Other").With("revision", d.Count("revision")+1), nil
		})})
		outcome(t, made, Done, "")
		close(p.let)
		if next := saves(t, <-over); next.Text("computer.name") != "Other" || next.Text("nativeHosts.codex.executablePath") != "/x/codex" {
			t.Fatalf("%s", document.Compact(next))
		}
	})
}

// hung reads a file that nothing interrupts.
type hung struct{ end chan struct{} }

func (h hung) Check(context.Context, settings.CodexPick) (settings.Checked, *settings.SchemaRefusal, error) {
	<-h.end
	return handing("/x/codex", chosenDigest), &settings.SchemaRefusal{Proof: "message"}, nil
}

func TestAFileThatHangsEndsWithinTheBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, _, _ := choosing(t, verified(t))
		file, rows := hung{make(chan struct{})}, &refusalRows{}
		s.deps.Codex, s.deps.Refusals, s.deps.Now = file, rows, time.Now
		begun := time.Now()
		checked := pick(t, s, "/x/codex")
		if took := time.Since(begun); took != choiceLimit+endLimit || checked.Failed != settings.CodexFailed || checked.Found != nil {
			t.Fatal(took, checked)
		}
		close(file.end)
		synctest.Wait()
		if checked.Report(t.Context()); len(rows.told) != 0 {
			t.Fatal("what nobody waited for was told", rows.told)
		}
	})
}

// A caller that goes takes the program with it. The program's own end is waited
// for, and nothing comes of it.
func TestACheckEndsWithItsCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, p, _ := choosing(t, verified(t))
		p.let = make(chan struct{})
		ctx, leave := context.WithCancel(t.Context())
		over := make(chan error)
		go func() {
			checked, err := Codexes{Settings: s}.Check(ctx, capability.CodexChoice{Path: "/x/codex"})
			if checked.Apply != nil || checked.Report != nil {
				err = errPort
			}
			over <- err
		}()
		synctest.Wait()
		leave()
		if err := <-over; !errors.Is(err, context.Canceled) || !p.ended.Load() || w.order() != "" {
			t.Fatal(err, p.ended.Load())
		}
	})
}

// The owner's last pick stands, whichever program ends first.
func TestALaterPickIsNotOvertakenByAnEarlierOne(t *testing.T) {
	for name, fails := range map[string]error{"found": nil, "failed": &settings.CodexFailure{Code: settings.CodexIncompatible}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _, _, _ := choosing(t, verified(t))
				slow := &program{answer: handing("/x/codex", chosenDigest), fails: fails, let: make(chan struct{})}
				s.deps.Codex = slow
				over := make(chan capability.CodexChecked)
				go func() { over <- pick(t, s, "/x/codex") }()
				synctest.Wait()
				fast := &program{answer: handing("/y/codex", otherDigest), let: make(chan struct{})}
				close(fast.let)
				s.deps.Codex = fast
				saved := saves(t, pick(t, s, "/y/codex"))
				close(slow.let)
				late := <-over
				if fails != nil {
					if !late.Unchanged(t.Context()) {
						t.Fatal("the failure of an earlier pick says something")
					}
					return
				}
				if got := applies(t, late); got.Status != capability.RecordRefused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || s.held != saved {
					t.Fatal(got.Status, got.Code)
				}
				// The next one is later again.
				s.deps.Codex = slow
				if next := saves(t, pick(t, s, "/x/codex")); next.Text("nativeHosts.codex.executablePath") != "/x/codex" {
					t.Fatal("a later pick was refused")
				}
			})
		})
	}
}

// An earlier pick that ends first is saved, and then the later one over it.
func TestPicksThatEndInOrderAreBothSaved(t *testing.T) {
	s, _, p, _ := choosing(t, verified(t))
	p.answer = handing("/x/codex", chosenDigest)
	first := pick(t, s, "/x/codex")
	p.answer = handing("/y/codex", otherDigest)
	second := pick(t, s, "/y/codex")
	saves(t, first)
	if next := saves(t, second); next.Text("nativeHosts.codex.executablePath") != "/y/codex" {
		t.Fatal("not the later one")
	}
}

// A check of the saved Codex counts for that one alone.
func TestACheckOfTheSavedCodexIsRefusedOverAnother(t *testing.T) {
	for name, row := range map[string]struct {
		fails error
		edit  settings.Change
	}{
		"another file":         {nil, codexAt("/y/codex")},
		"another file, failed": {&settings.CodexFailure{Code: settings.CodexUnsafe}, codexAt("/y/codex")},
		"chosen again": {nil, func(d *document.Object) (*document.Object, error) {
			return d.With("nativeHosts.generation", d.Count("nativeHosts.generation")+1).With("revision", d.Count("revision")+1), nil
		}},
		"forgotten": {nil, settings.ClearHost},
	} {
		s, _, p, _ := choosing(t, chosenCodex(t))
		p.answer, p.fails = handing("/x/codex", chosenDigest), row.fails
		checked := pick(t, s, "")
		if p.asked.Path != "/x/codex" || p.asked.Expected != nil {
			t.Fatal("asked", p.asked)
		}
		if made := change(t, s, ChangeCommand{Edit: row.edit, Host: true}); made.Status != Done {
			t.Fatal(made.Status, made.Code)
		}
		saved, controls := s.held, provenOf(t, s)
		if checked.Unchanged != nil && checked.Unchanged(t.Context()) {
			t.Error(name, "says nothing")
		}
		if got := applies(t, checked); got.Status != capability.RecordRefused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || s.held != saved || provenOf(t, s) != controls {
			t.Error(name, got.Status, got.Code)
		}
	}
	// Any other change leaves it.
	s, _, p, _ := choosing(t, chosenCodex(t))
	p.answer = handing("/x/codex", chosenDigest)
	checked := pick(t, s, "")
	change(t, s, ChangeCommand{Rule: settings.Change(func(d *document.Object) (*document.Object, error) {
		return d.With("computer.name", "Other").With("revision", d.Count("revision")+1), nil
	})})
	saves(t, checked)
}

func TestWithoutASavedCodexNoneIsChecked(t *testing.T) {
	s, _, p, _ := choosing(t, verified(t))
	if checked := pick(t, s, ""); !checked.Unconfigured || checked.Apply != nil || p.runs.Load() != 0 {
		t.Fatalf("%+v", checked)
	}
	s.deps.Codex = nil
	if checked := pick(t, s, "/x/codex"); checked.Failed != settings.CodexFailed {
		t.Fatalf("%+v", checked)
	}
}

// handedOver is a document whose saved Codex has a proven handoff.
func handedOver(t *testing.T) *document.Object {
	t.Helper()
	held, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	codex, err := document.Decode([]byte(`{"executablePath":"/x/codex","localVerification":{},"taskSource":{"evidence":{"handoff":{"status":"supported"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	return held.With("nativeHosts.codex", codex)
}

// proving is a saved document whose Codex at /x/codex has a proven handoff.
func proving(t *testing.T) *document.Object {
	t.Helper()
	s, _, p, _ := choosing(t, verified(t))
	p.answer = handing("/x/codex", chosenDigest)
	return saves(t, pick(t, s, "/x/codex"))
}

func closed() chan struct{} {
	let := make(chan struct{})
	close(let)
	return let
}

// A Codex that proves less replaces a proven one only where that is gone, or is the
// same file.
func TestACodexThatProvesLessReplacesOnlyOneThatIsGone(t *testing.T) {
	for name, row := range map[string]struct {
		path string
		gone []string
		done bool
	}{
		"another file": {"/y/codex", nil, false}, "over a missing one": {"/y/codex", []string{"/x/codex"}, true}, "the same file": {"/x/codex", nil, true},
	} {
		s, _, p, at := choosing(t, proving(t))
		p.answer, at.gone = lacking(row.path, otherDigest), row.gone
		checked := pick(t, s, row.path)
		if !slices.Equal(at.asked, []string{"missing /x/codex"}) {
			t.Fatal(name, at.asked)
		}
		before := s.held
		got := applies(t, checked)
		if row.done && (got.Status != capability.RecordDone || got.Document.Text("nativeHosts.codex.executablePath") != row.path) ||
			!row.done && (got.Status != capability.RecordRefused || got.Code != string(settings.CodexIncompatible) || s.held != before) {
			t.Error(name, got.Status, got.Code)
		}
	}
	// What was gone as it was looked at is no other file.
	s, _, p, at := choosing(t, proving(t))
	p.answer, at.gone = lacking("/y/codex", otherDigest), []string{"/x/codex"}
	checked := pick(t, s, "/y/codex")
	p.answer = handing("/z/codex", chosenDigest)
	host, err := settings.HostOf(p.answer, s.deps.BuildID)
	if err != nil {
		t.Fatal(err)
	}
	change(t, s, ChangeCommand{Rule: settings.RecordHost(host, "2030-01-01T00:00:00.000Z"), Host: true})
	if got := applies(t, checked); got.Status != capability.RecordRefused {
		t.Error("over another proven one", got.Status)
	}
}

// What a search read there is not there any more: nothing is known about any file.
func TestAStaleDiscoverySavesNothing(t *testing.T) {
	s, w, p, at := choosing(t, chosenCodex(t))
	p.fails = &settings.CodexFailure{Code: settings.CodexStale}
	checked := pick(t, s, "/x/codex")
	if checked.Failed != settings.CodexStale || checked.Apply != nil || checked.Announce != nil || w.order() != "" || len(at.asked) != 0 {
		t.Fatalf("%+v", checked)
	}
}

func TestAFailedCheckIsRecordedOnlyOfTheSavedCodex(t *testing.T) {
	revision := func(d *document.Object) uint64 { return d.Count("revision") }
	for name, row := range map[string]struct {
		saved     *document.Object
		unread    bool
		path      string
		canonical string
		unchanged bool
	}{
		"another file":             {handedOver(t), false, "/y/codex", "/y/codex", true},
		"a file nobody can follow": {handedOver(t), false, "/y/codex", "", true},
		"the saved file":           {handedOver(t), false, "/x/codex", "/x/codex", false},
		"a link to the saved file": {handedOver(t), false, "/y/link", "/x/codex", false},
		"no saved Codex":           {handedOver(t).With("nativeHosts.codex", nil), false, "/y/codex", "/y/codex", false},
		"a file not read back":     {handedOver(t), true, "/y/codex", "/y/codex", false},
		"no document":              {nil, false, "/y/codex", "/y/codex", false},
	} {
		s := New(Dependencies{WithTimeout: context.WithTimeout, Now: time.Now, CodexFiles: &places{links: map[string]string{row.path: row.canonical}},
			Codex: &program{fails: &settings.CodexFailure{Code: settings.CodexIncompatible, Version: "1.2.3"}, let: closed()}})
		s.held, s.unread = row.saved, row.unread
		s.mark()
		if got := pick(t, s, row.path).Unchanged(t.Context()); got != row.unchanged {
			t.Error(name, got)
		}
	}
	for code, says := range map[settings.CodexCode]string{
		settings.CodexIncompatible: "This Codex version (1.2.3) is not supported yet.", settings.CodexUnsafe: "",
	} {
		s, _, p, _ := choosing(t, chosenCodex(t))
		p.fails = &settings.CodexFailure{Code: code, Version: "1.2.3"}
		before := s.held
		next := saves(t, pick(t, s, ""))
		if revision(next) != revision(before)+1 || next.Text("nativeHosts.codex.executablePath") != "/x/codex" || next.Get("nativeHosts.codex.localVerification") != nil ||
			says != "" && next.Text("setup.hosts.unavailable") != says || says == "" && strings.Contains(next.Text("setup.hosts.unavailable"), "not supported") {
			t.Error(code, string(document.Compact(next.At("setup.hosts"))))
		}
	}
}

// A check that contradicts itself found nothing out.
func TestAContradictionIsAFailedCheck(t *testing.T) {
	s, _, p, _ := choosing(t, chosenCodex(t))
	p.answer = handing("/x/codex", chosenDigest)
	p.answer.Controls.ExecutableSHA256 = otherDigest
	if checked := pick(t, s, ""); checked.Failed != settings.CodexFailed || checked.Found != nil {
		t.Fatalf("%+v", checked)
	}
}

// One check writes at most one row, of the proof that refused first, whether
// something was found or not.
func TestARefusedProofIsReportedWithItsTime(t *testing.T) {
	refused := settings.SchemaRefusal{Proof: "message", Code: "LACKING"}
	for name, fails := range map[string]error{"found": nil, "failed": &settings.CodexFailure{Code: settings.CodexIncompatible}} {
		synctest.Test(t, func(t *testing.T) {
			s, _, p, _ := choosing(t, verified(t))
			rows := &refusalRows{}
			p.answer, p.fails, p.refused, p.let = handing("/x/codex", chosenDigest), fails, &refused, make(chan struct{})
			s.deps.Refusals, s.deps.Now = rows, time.Now
			time.AfterFunc(3*time.Second, func() { close(p.let) })
			checked := pick(t, s, "/x/codex")
			if len(rows.told) != 0 {
				t.Fatal(name, "told before it was admitted")
			}
			checked.Report(t.Context())
			if !slices.Equal(rows.told, []settings.SchemaRefusal{refused}) || rows.took[0] != 3*time.Second {
				t.Fatal(name, rows)
			}
			p.refused = nil
			if pick(t, s, "/x/codex").Report(t.Context()); len(rows.told) != 1 {
				t.Fatal(name, "a row of nothing")
			}
		})
	}
}

// The measurement of a check counts only with its written record.
func TestTheControlsOfAPickCountOnlyWithItsRecord(t *testing.T) {
	s, w, p, _ := choosing(t, verified(t))
	before := &settings.Controls{ExecutableSHA256: otherDigest}
	s.measured.held = before
	p.answer = handing("/x/codex", chosenDigest)
	w.save = errPort
	if got := applies(t, pick(t, s, "/x/codex")); got.Status == capability.RecordDone || provenOf(t, s) != before {
		t.Fatal(got.Status, provenOf(t, s))
	}
}

// The answer of a choice is lost and the next engine cannot know what became of it.
// Named as an end of the Task route it is held against what was saved: another
// Codex took the route away, and otherwise the route waits for the owner.
func TestALostChoiceHoldsTheRouteUnlessItWasSaved(t *testing.T) {
	lost := PublishCommand{Unanswered: []Asked{{Kind: "clearCodexRoute", Now: "2026-10-04T10:00:00.000Z", Input: []byte(`{}`)}}}
	for name, saved := range map[string]bool{"saved": true, "not saved": false} {
		s, w := open(t, routed(t))
		s.deps.Codex, s.deps.CodexFiles, s.deps.BuildID = &program{answer: handing("/y/codex", otherDigest), let: closed()}, &places{}, strings.Repeat("c", 64)
		if saved {
			saves(t, pick(t, s, "/y/codex"))
		}
		next, _ := started(t, w)
		p := &program{answer: handing("/y/codex", otherDigest), let: closed()}
		next.deps.Codex, next.deps.BuildID = p, strings.Repeat("c", 64)
		if _, err := next.Publish(t.Context(), lost); err != nil {
			t.Fatal(err)
		}
		shown, err := next.Snapshot(t.Context(), SnapshotQuery{})
		if err != nil || shown.Withheld == saved || p.runs.Load() != 0 {
			t.Fatal(name, shown.Withheld, p.runs.Load(), err)
		}
		if saved {
			continue
		}
		chosen := pick(t, next, "/y/codex")
		if recorded, err := chosen.Apply(ByOwner(t.Context())); err != nil || recorded.Status != capability.RecordDone {
			t.Fatal(recorded, err)
		}
		if shown, err = next.Snapshot(t.Context(), SnapshotQuery{}); err != nil || shown.Withheld {
			t.Fatal("his next choice ended nothing", err)
		}
	}
}
