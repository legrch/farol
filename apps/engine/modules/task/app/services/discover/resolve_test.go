package discover

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

const (
	bundled = "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"
	npm     = "/home/owner/.nvm/versions/node/v24/bin/codex"
)

var openAI = codex.Inspection{Verified: true, Trusted: true}

// program is one disposable stand-in executable: its bytes, its file, its
// signature and what its schema would prove.
type program struct {
	link      string
	identity  codex.Identity
	signature codex.Inspection
	proof     codex.Probed
	refusal   *codex.Failure
}

// machine stands for the files, the signatures and the probe.
type machine struct {
	files map[string]*program
	// ran are the executables that were run, in order.
	ran []string
	// before happens between the judging of a file and its run.
	before func(path string)
}

func (m *machine) Entry(name string) codex.Entry {
	if m.files[name] == nil {
		return codex.Absent
	}
	return codex.Named
}

func (m *machine) Resolve(name string) (string, codex.Refusal) {
	if link := m.files[name].link; link != "" {
		return link, ""
	}
	return name, ""
}

func (m *machine) Versions(string) []string { return nil }

func (m *machine) Identify(_ context.Context, path string) codex.Identified {
	file := m.files[path]
	if file == nil || file.link != "" {
		return codex.Identified{Refusal: codex.Unreadable}
	}
	return codex.Identified{Identity: file.identity}
}

func (m *machine) Inspect(_ context.Context, path string) codex.Inspection {
	return m.files[path].signature
}

func (m *machine) Pick(_ context.Context, name string, expected *codex.Expected) (codex.Probed, error) {
	if m.before != nil {
		m.before(name)
	}
	file := m.files[name]
	if expected == nil || *expected != (codex.Expected{Path: name, SHA256: file.identity.Digest}) {
		return codex.Probed{}, &codex.Failure{Code: codex.CandidateStale}
	}
	m.ran = append(m.ran, name)
	if file.refusal != nil {
		return codex.Probed{}, file.refusal
	}
	proof := file.proof
	proof.Path, proof.SHA256 = name, file.identity.Digest
	return proof, nil
}

func proven(digest string) *program {
	stands := codex.Witness{SchemaSHA256: "s"}
	return &program{identity: codex.Identity{Inode: 1, Digest: digest}, signature: openAI,
		proof: codex.Probed{Version: "1.0.0", Handoff: stands, Followup: stands, Message: stands, Interrupt: stands, Unattended: stands}}
}

// agents searches the places in the given order.
func agents(m *machine, paths ...string) *Service {
	var places codex.Places
	for _, path := range paths {
		places.Fixed = append(places.Fixed, codex.Place{Path: path, Source: codex.SourceHomebrew})
	}
	return New(Dependencies{Places: places, Files: m, Signatures: m, Probe: m, WithTimeout: context.WithTimeout})
}

// resolved is the path that was answered, or the code of why there is none.
func resolved(t *testing.T, s *Service, saved codex.Expected) string {
	t.Helper()
	result, err := s.Resolve(context.Background(), ResolveQuery{Saved: saved})
	if err == nil {
		return result.Probed.Path
	}
	var failed *codex.Failure
	if !errors.As(err, &failed) {
		t.Fatal(err)
	}
	return failed.Code
}

func TestResolveSkipsAnIncompatibleInstallation(t *testing.T) {
	old := proven("old")
	old.refusal = &codex.Failure{Code: codex.Incompatible, Detail: codex.CompactionLacking}
	m := &machine{files: map[string]*program{bundled: old, npm: proven("new")}}
	if got := resolved(t, agents(m, bundled, npm), codex.Expected{}); got != npm || !slices.Equal(m.ran, []string{bundled, npm}) {
		t.Fatal(got, m.ran)
	}
	m.files[npm].refusal = &codex.Failure{Code: codex.ProbeFailed}
	m.ran = nil
	if got := resolved(t, agents(m, bundled, npm), codex.Expected{}); got != codex.Incompatible {
		t.Fatal("not the refusal of the first: ", got)
	}
}

func TestResolveRunsNothingThatIsNotOffered(t *testing.T) {
	for name, signature := range map[string]codex.Inspection{
		"unsigned":   {},
		"other team": {Verified: true, Team: "OTHER"},
	} {
		file := proven("a")
		file.signature = signature
		m := &machine{files: map[string]*program{npm: file}}
		saved := codex.Expected{Path: npm, SHA256: "a"}
		if got := resolved(t, agents(m, npm), saved); got != codex.HostNotConfigured || len(m.ran) != 0 {
			t.Error(name, got, m.ran)
		}
	}
	// The npm entry is a JavaScript launcher behind a link; no signature is on it.
	const launcher = "/opt/homebrew/lib/node_modules/@openai/codex/bin/codex.js"
	wrapper := proven("js")
	wrapper.signature = codex.Inspection{}
	m := &machine{files: map[string]*program{brew: {link: launcher}, launcher: wrapper}}
	if got := resolved(t, agents(m, brew), codex.Expected{}); got != codex.HostNotConfigured || len(m.ran) != 0 {
		t.Error("a launcher: ", got, m.ran)
	}
	if got := resolved(t, agents(&machine{}), codex.Expected{}); got != codex.HostNotConfigured {
		t.Error("nothing at all: ", got)
	}
}

func TestResolveDoesNotTakeAFileReplacedAfterItWasJudged(t *testing.T) {
	m := &machine{files: map[string]*program{bundled: proven("a"), npm: proven("b")}}
	m.before = func(path string) {
		if path == bundled {
			m.files[bundled] = proven("replaced")
		}
	}
	if got := resolved(t, agents(m, bundled, npm), codex.Expected{}); got != npm || !slices.Equal(m.ran, []string{npm}) {
		t.Fatal(got, m.ran)
	}
}

func TestResolveAsksForEveryProofButTheFollowUp(t *testing.T) {
	lacks := codex.Witness{Code: "LACKING"}
	for name, change := range map[string]func(*codex.Probed){
		"handoff":    func(p *codex.Probed) { p.Handoff = lacks },
		"message":    func(p *codex.Probed) { p.Message = lacks },
		"interrupt":  func(p *codex.Probed) { p.Interrupt = lacks },
		"unattended": func(p *codex.Probed) { p.Unattended = lacks },
	} {
		file := proven("a")
		change(&file.proof)
		if got := resolved(t, agents(&machine{files: map[string]*program{npm: file}}, npm), codex.Expected{}); got != lacks.Code {
			t.Error(name, got)
		}
	}
	file := proven("a")
	file.proof.Followup = lacks
	result, err := agents(&machine{files: map[string]*program{npm: file}}, npm).Resolve(context.Background(), ResolveQuery{})
	if err != nil || result.Probed.Followup != lacks {
		t.Fatal(result, err)
	}
}

func TestResolveRunsAnUnchangedFileOnceAndKeepsNoFailure(t *testing.T) {
	file := proven("a")
	m := &machine{files: map[string]*program{npm: file}}
	s := agents(m, npm)
	for _, step := range []struct {
		name   string
		change func()
		want   string
		runs   int
	}{
		{"a failure", func() { file.refusal = &codex.Failure{Code: codex.ProbeFailed} }, codex.ProbeFailed, 1},
		{"the failure again", func() {}, codex.ProbeFailed, 2},
		{"it works", func() { file.refusal = nil }, npm, 3},
		{"the same file", func() {}, npm, 3},
		{"the same bytes in another file", func() { file.identity.Inode = 2 }, npm, 4},
		{"other bytes", func() { file.identity.Digest = "b" }, npm, 5},
	} {
		step.change()
		if got := resolved(t, s, codex.Expected{}); got != step.want || len(m.ran) != step.runs {
			t.Fatal(step.name, got, m.ran)
		}
	}
}

func TestResolvePrefersTheSavedExecutableWhileItsBytesAreThose(t *testing.T) {
	const picked = "/picked/codex"
	m := &machine{files: map[string]*program{bundled: proven("a"), picked: proven("saved")}}
	saved := codex.Expected{Path: picked, SHA256: "saved"}
	if got := resolved(t, agents(m, bundled), saved); got != picked || !slices.Equal(m.ran, []string{picked}) {
		t.Fatal(got, m.ran)
	}
	m.files[picked] = proven("changed")
	m.ran = nil
	if got := resolved(t, agents(m, bundled), saved); got != bundled || !slices.Equal(m.ran, []string{bundled}) {
		t.Fatal("a changed saved file was taken: ", got, m.ran)
	}
	// A saved one that does not qualify is run once, and its refusal is the first.
	m.files[bundled].refusal = &codex.Failure{Code: codex.ProbeFailed}
	m.files[bundled].identity.Inode = 2
	m.ran = nil
	if got := resolved(t, agents(m, bundled), codex.Expected{Path: bundled, SHA256: "a"}); got != codex.ProbeFailed || len(m.ran) != 1 {
		t.Fatal(got, m.ran)
	}
}

func TestResolveEndsWithItsCaller(t *testing.T) {
	ctx, leave := context.WithCancel(context.Background())
	leave()
	m := &machine{files: map[string]*program{npm: proven("a")}}
	if _, err := agents(m, npm).Resolve(ctx, ResolveQuery{}); !errors.Is(err, context.Canceled) || len(m.ran) != 0 {
		t.Fatal(err, m.ran)
	}
}
