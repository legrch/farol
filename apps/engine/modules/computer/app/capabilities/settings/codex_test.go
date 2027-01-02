package settings

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	systemclock "github.com/legrch/farol/pkg/clock"
)

const unavailable = "CODEX_HOST_HANDOFF_UNAVAILABLE"

// handing is found with a proven handoff and message.
func handing(path, digest string) settings.Checked {
	checked := found(path, digest)
	checked.Handoff = settings.Proof{
		BaseSchemaSHA256: checked.SchemaSHA256,
		SchemaSHA256:     strings.Repeat("e", 64),
	}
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

// choosing is a owner whose check of a Codex answers what p says, at once.
func choosing(t *testing.T, saved *document.Object) (*Capability, *world, *program, *places) {
	t.Helper()
	s, w := open(t, saved)
	p, at := &program{let: make(chan struct{})}, &places{}
	close(p.let)
	s.deps.Codex, s.deps.CodexFiles, s.deps.BuildID = p, at, strings.Repeat("c", 64)
	return s, w, p, at
}

func pick(t *testing.T, s *Capability, path string) capabilityport.CodexChecked {
	t.Helper()
	checked, err := s.Check(t.Context(), settings.CodexChoice{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return checked
}

func applies(t *testing.T, checked capabilityport.CodexChecked) connector.Recorded {
	t.Helper()
	recorded, err := checked.Apply(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return recorded
}

func saves(t *testing.T, checked capabilityport.CodexChecked) *document.Object {
	t.Helper()
	recorded := applies(t, checked)
	if recorded.Status != connector.RecordDone {
		t.Fatal(recorded.Status, recorded.Code)
	}
	return recorded.Document
}

var clearCodex = requested("clearCodexHost", `{}`)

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
	if pick(t, s, "/y/codex"); len(at.asked) != 0 {
		t.Fatal("looked", at.asked)
	}
	expected := &settings.Codex{
		ExecutablePath:   "/x/codex",
		ExecutableSHA256: chosenDigest,
	}
	if _, err := s.Check(t.Context(), settings.CodexChoice{
		Path:     "/x/codex",
		Expected: expected,
	}); err != nil || p.asked.Expected != expected {
		t.Fatal("the offered file was not named", err)
	}
}

// The program may take as long as it likes: a change of the settings waits for
// none of it, and what it saved meanwhile stays.
func TestNothingIsHeldWhileTheProgramRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, p, _ := choosing(t, verified(t))
		p.answer, p.let = handing("/x/codex", chosenDigest), make(chan struct{})
		s.deps.Reservation = booking{publish: func(context.Context) (func(), string) { return func() {}, "" }}
		over := make(chan capabilityport.CodexChecked)
		go func() { over <- pick(t, s, "/x/codex") }()
		synctest.Wait()
		if p.runs.Load() != 1 || !p.bounded || w.order() != "" {
			t.Fatal("not running", p.runs.Load())
		}
		made := change(t, s, requested("rename", `{"name":"Other"}`))
		outcome(t, made, Done, "")
		close(p.let)
		if next := saves(t, <-over); next.Text("computer.name") != "Other" || next.Text("nativeHosts.codex.executablePath") != "/x/codex" {
			t.Fatalf("%s", document.Compact(next))
		}
	})
}

// hung reads a file that nothing interrupts.
type hung struct {
	end chan struct{}
}

func (h hung) Check(context.Context, settings.CodexPick) (*peerport.CheckResult, error) {
	<-h.end
	return &peerport.CheckResult{
		Found:   handing("/x/codex", chosenDigest),
		Refused: &settings.SchemaRefusal{Proof: "message"},
	}, nil
}

func TestAFileThatHangsEndsWithinTheBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, _, _ := choosing(t, verified(t))
		file, rows := hung{make(chan struct{})}, &refusalRows{}
		s.deps.Codex, s.deps.Refusals, s.deps.Now = file, rows, time.Now
		begun := time.Now()
		checked := pick(t, s, "/x/codex")
		if took := time.Since(begun); took != choiceLimit+endLimit || checked.Failed != domain.CodexFailed || checked.Found != nil {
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
			checked, err := s.Check(ctx, settings.CodexChoice{Path: "/x/codex"})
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

// What the owner chose, chose again or removed while a program ran stands, in
// whatever order the picks reached the engine: the late one is refused and he sees it.
func TestAPickIsRefusedOverALaterChoice(t *testing.T) {
	remove := func(t *testing.T, s *Capability) {
		outcome(t, change(t, s, clearCodex), Done, "")
	}
	choose := func(path string) func(*testing.T, *Capability) {
		return func(t *testing.T, s *Capability) {
			s.deps.Now = func() time.Time { return time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC) }
			s.deps.Codex = &program{
				answer: handing(path, chosenDigest),
				let:    closed(),
			}
			saves(t, pick(t, s, path))
		}
	}
	for name, row := range map[string]struct {
		saved func(*testing.T) *document.Object
		later func(*testing.T, *Capability)
	}{
		"another one":           {verified, choose("/y/codex")},
		"the saved one again":   {proving, choose("/x/codex")},
		"a removal":             {proving, remove},
		"another one over none": {proving, func(t *testing.T, s *Capability) { remove(t, s); choose("/y/codex")(t, s) }},
	} {
		for _, fails := range []error{nil, &domain.CodexFailure{Code: domain.CodexIncompatible}} {
			s, _, p, _ := choosing(t, row.saved(t))
			p.answer, p.fails = handing("/z/codex", otherDigest), fails
			late := pick(t, s, "/z/codex")
			row.later(t, s)
			saved := s.held
			if fails != nil {
				if !late.Unchanged(t.Context()) {
					t.Error(name, "the failure of an earlier pick says something")
				}
				continue
			}
			if got := applies(t, late); got.Status != connector.RecordRefused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || s.held != saved {
				t.Error(name, got.Status, got.Code)
			}
		}
	}
}

// A check that came too late took nothing away, also where the writer was lost
// meanwhile: the next engine holds nothing for it.
func TestALateCheckOverALostWriterHoldsNothing(t *testing.T) {
	for name, path := range map[string]string{
		"a pick":           "/z/codex",
		"of the saved one": "",
	} {
		s, w, p, _ := choosing(t, routed(t))
		p.answer = handing("/z/codex", otherDigest)
		late := pick(t, s, path)
		outcome(t, change(t, s, clearCodex), Done, "")
		s.lose()
		if got, err := late.Apply(asOwner(t.Context())); err != nil || got.Status == connector.RecordDone {
			t.Fatal(name, got, err)
		}
		next, _ := started(t, w)
		next.Publish(t.Context(), Left{})
		if shown := next.Snapshot(t.Context()); shown.Withheld {
			t.Error(name, "is held")
		}
	}
}

// What is shown after a write that was not read back may be a Codex the owner has
// replaced. The file is read once more, and without it nothing runs.
func TestNoCodexRunsOverAnUnreadFile(t *testing.T) {
	for _, path := range []string{"", "/x/codex"} {
		s, w, p, _ := choosing(t, chosenCodex(t))
		p.answer = handing("/y/codex", chosenDigest)
		w.file = w.file.With("nativeHosts.codex.executablePath", "/y/codex")
		s.unread, w.loads = true, 1
		if checked := pick(t, s, path); checked.Refused != codeReadFailed || checked.Apply != nil || p.runs.Load() != 0 {
			t.Fatalf("%q %+v", path, checked)
		}
		w.loads = 0
		if checked := pick(t, s, path); checked.Refused != "" || path == "" && p.asked.Path != "/y/codex" {
			t.Fatalf("%q %+v, asked %+v", path, checked, p.asked)
		}
	}
}

// A check of the saved Codex counts for that one alone.
func TestACheckOfTheSavedCodexIsRefusedOverAnother(t *testing.T) {
	for name, row := range map[string]struct {
		fails error
		path  string
	}{
		"another file":         {nil, "/y/codex"},
		"another file, failed": {&domain.CodexFailure{Code: domain.CodexUnsafe}, "/y/codex"},
		"chosen again":         {nil, "/x/codex"},
		"forgotten":            {nil, ""},
	} {
		original := chosenCodex(t)
		before := settings.SavedCodexOf(original)
		s, w, p, _ := choosing(t, original)
		verifiedAt, err := time.Parse(time.RFC3339Nano, before.VerifiedAt)
		if err != nil {
			t.Fatal(err)
		}
		w.now = verifiedAt
		p.answer, p.fails = handing("/x/codex", chosenDigest), row.fails
		checked := pick(t, s, "")
		if p.asked.Path != "/x/codex" || p.asked.Expected != nil {
			t.Fatal("asked", p.asked)
		}
		if row.path == "" {
			outcome(t, change(t, s, clearCodex), Done, "")
		} else {
			p.answer, p.fails = handing(row.path, chosenDigest), nil
			next := saves(t, pick(t, s, row.path))
			if row.path == before.Path {
				after := settings.SavedCodexOf(next)
				if after.Path != before.Path || after.VerifiedAt != before.VerifiedAt || after.Generation <= before.Generation {
					t.Fatalf("expected only generation to advance: %+v to %+v", before, after)
				}
			}
		}
		saved, controls := s.held, provenOf(t, s)
		if checked.Unchanged != nil && checked.Unchanged(t.Context()) {
			t.Error(name, "says nothing")
		}
		if got := applies(t, checked); got.Status != connector.RecordRefused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || s.held != saved || provenOf(t, s) != controls {
			t.Error(name, got.Status, got.Code)
		}
	}
	// Any other change leaves it.
	s, _, p, _ := choosing(t, chosenCodex(t))
	p.answer = handing("/x/codex", chosenDigest)
	checked := pick(t, s, "")
	change(t, s, requested("rename", `{"name":"Other"}`))
	saves(t, checked)
}

func TestWithoutASavedCodexNoneIsChecked(t *testing.T) {
	s, _, p, _ := choosing(t, verified(t))
	if checked := pick(t, s, ""); checked.Refused != codeUnconfigured || checked.Apply != nil || p.runs.Load() != 0 {
		t.Fatalf("%+v", checked)
	}
	s.deps.Codex = nil
	if checked := pick(t, s, "/x/codex"); checked.Failed != domain.CodexFailed {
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
		"another file":       {"/y/codex", nil, false},
		"over a missing one": {"/y/codex", []string{"/x/codex"}, true},
		"the same file":      {"/x/codex", nil, true},
	} {
		s, _, p, at := choosing(t, proving(t))
		p.answer, at.gone = lacking(row.path, otherDigest), row.gone
		checked := pick(t, s, row.path)
		if !slices.Equal(at.asked, []string{"missing /x/codex"}) {
			t.Fatal(name, at.asked)
		}
		before := s.held
		got := applies(t, checked)
		if row.done && (got.Status != connector.RecordDone || got.Document.Text("nativeHosts.codex.executablePath") != row.path) ||
			!row.done && (got.Status != connector.RecordRefused || got.Code != string(domain.CodexIncompatible) || s.held != before) {
			t.Error(name, got.Status, got.Code)
		}
	}
	// A host change that was not saved hides the proof in memory; the file still has it.
	hidden, _, less, _ := choosing(t, proving(t))
	hidden.held = hidden.held.With("nativeHosts.codex.taskSource", nil)
	hidden.mark()
	less.answer = lacking("/y/codex", otherDigest)
	if got := applies(t, pick(t, hidden, "/y/codex")); got.Status != connector.RecordRefused || got.Code != string(domain.CodexIncompatible) {
		t.Error("the file was not asked", got.Status, got.Code)
	}
	// What was gone as it was looked at is no other file.
	s, _, p, at := choosing(t, proving(t))
	p.answer, at.gone = lacking("/y/codex", otherDigest), []string{"/x/codex"}
	checked := pick(t, s, "/y/codex")
	p.answer = handing("/z/codex", chosenDigest)
	saves(t, pick(t, s, "/z/codex"))
	if got := applies(t, checked); got.Status != connector.RecordRefused {
		t.Error("over another proven one", got.Status)
	}
}

// What a search read there is not there any more: nothing is known about any file.
func TestAStaleDiscoverySavesNothing(t *testing.T) {
	s, w, p, at := choosing(t, chosenCodex(t))
	p.fails = &domain.CodexFailure{Code: domain.CodexStale}
	checked := pick(t, s, "/x/codex")
	if checked.Failed != domain.CodexStale || checked.Apply != nil || checked.Announce != nil || w.order() != "" || len(at.asked) != 0 {
		t.Fatalf("%+v", checked)
	}
}

func TestAFailedCheckIsRecordedOnlyOfTheSavedCodex(t *testing.T) {
	revision := func(d *document.Object) uint64 { return d.Count("revision") }
	for name, row := range map[string]struct {
		saved     *document.Object
		path      string
		canonical string
		unchanged bool
	}{
		"another file":             {handedOver(t), "/y/codex", "/y/codex", true},
		"a file nobody can follow": {handedOver(t), "/y/codex", "", true},
		"the saved file":           {handedOver(t), "/x/codex", "/x/codex", false},
		"a link to the saved file": {handedOver(t), "/y/link", "/x/codex", false},
		"no saved Codex":           {handedOver(t).With("nativeHosts.codex", nil), "/y/codex", "/y/codex", false},
		"no document":              {nil, "/y/codex", "/y/codex", false},
	} {
		s := New(Deps{
			Deadlines:  systemclock.System{},
			Now:        time.Now,
			CodexFiles: &places{links: map[string]string{row.path: row.canonical}},
			Codex: &program{
				fails: &domain.CodexFailure{
					Code:    domain.CodexIncompatible,
					Version: "1.2.3",
				},
				let: closed(),
			},
		})
		s.held = row.saved
		s.mark()
		if got := pick(t, s, row.path).Unchanged(t.Context()); got != row.unchanged {
			t.Error(name, got)
		}
	}
	for code, says := range map[domain.CodexCode]string{
		domain.CodexIncompatible: "This Codex version (1.2.3) is not supported yet.",
		domain.CodexUnsafe:       "",
	} {
		s, _, p, _ := choosing(t, chosenCodex(t))
		p.fails = &domain.CodexFailure{
			Code:    code,
			Version: "1.2.3",
		}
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
	if checked := pick(t, s, ""); checked.Failed != domain.CodexFailed || checked.Found != nil {
		t.Fatalf("%+v", checked)
	}
}

// One check writes at most one row, of the proof that refused first, whether
// something was found or not.
func TestARefusedProofIsReportedWithItsTime(t *testing.T) {
	refused := settings.SchemaRefusal{
		Proof: "message",
		Code:  "LACKING",
	}
	for name, fails := range map[string]error{
		"found":  nil,
		"failed": &domain.CodexFailure{Code: domain.CodexIncompatible},
	} {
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
			if !slices.Equal(rows.told, []audit.Own{rowOf(refused, 3*time.Second)}) {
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
	if got := applies(t, pick(t, s, "/x/codex")); got.Status == connector.RecordDone || provenOf(t, s) != before {
		t.Fatal(got.Status, provenOf(t, s))
	}
}

// The answer of a choice is lost and the next engine cannot know what became of it.
// Named as an end of the Task route it is held against what was saved: another
// Codex took the route away, and otherwise the route waits for the owner.
func TestALostChoiceHoldsTheRouteUnlessItWasSaved(t *testing.T) {
	lost := Left{Unanswered: []request.Asked{{
		Kind:  "clearCodexRoute",
		Now:   "2026-10-04T10:00:00.000Z",
		Input: []byte(`{}`),
	}}}
	for name, saved := range map[string]bool{
		"saved":     true,
		"not saved": false,
	} {
		s, w := open(t, routed(t))
		s.deps.Codex, s.deps.CodexFiles, s.deps.BuildID = &program{
			answer: handing("/y/codex", otherDigest),
			let:    closed(),
		}, &places{}, strings.Repeat("c", 64)
		if saved {
			saves(t, pick(t, s, "/y/codex"))
		}
		next, _ := started(t, w)
		p := &program{
			answer: handing("/y/codex", otherDigest),
			let:    closed(),
		}
		next.deps.Codex, next.deps.BuildID = p, strings.Repeat("c", 64)
		next.Publish(t.Context(), lost)
		shown := next.Snapshot(t.Context())
		if shown.Withheld == saved || p.runs.Load() != 0 {
			t.Fatal(name, shown.Withheld, p.runs.Load())
		}
		if saved {
			continue
		}
		chosen := pick(t, next, "/y/codex")
		if recorded, err := chosen.Apply(asOwner(t.Context())); err != nil || recorded.Status != connector.RecordDone {
			t.Fatal(recorded, err)
		}
		if shown = next.Snapshot(t.Context()); shown.Withheld {
			t.Fatal("his next choice ended nothing")
		}
	}
}
