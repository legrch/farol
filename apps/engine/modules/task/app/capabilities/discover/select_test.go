package discover

import (
	"context"
	"errors"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

const bundled = "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"

func TestResolveSkipsAnIncompatibleInstallation(t *testing.T) {
	old := proven("old")
	old.refusal = &domain.CodexFailure{
		Code:   codex.Incompatible,
		Detail: codex.CompactionLacking,
	}
	m := &machine{files: map[string]*program{
		bundled: old,
		npm:     proven("new"),
	}}
	if got := resolved(t, agents(m, bundled, npm), codex.Expected{}); got != npm || !slices.Equal(m.ran, []string{bundled, npm}) {
		t.Fatal(got, m.ran)
	}
	m.files[npm].refusal = &domain.CodexFailure{Code: codex.ProbeFailed}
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
		saved := codex.Expected{
			Path:   npm,
			SHA256: "a",
		}
		if got := resolved(t, agents(m, npm), saved); got != codex.HostNotConfigured || len(m.ran) != 0 {
			t.Error(name, got, m.ran)
		}
	}
	// The npm entry is a JavaScript launcher behind a link; no signature is on it.
	const launcher = "/opt/homebrew/lib/node_modules/@openai/codex/bin/codex.js"
	wrapper := proven("js")
	wrapper.signature = codex.Inspection{}
	m := &machine{files: map[string]*program{
		brew:     {link: launcher},
		launcher: wrapper,
	}}
	if got := resolved(t, agents(m, brew), codex.Expected{}); got != codex.HostNotConfigured || len(m.ran) != 0 {
		t.Error("a launcher: ", got, m.ran)
	}
	if got := resolved(t, agents(&machine{}), codex.Expected{}); got != codex.HostNotConfigured {
		t.Error("nothing at all: ", got)
	}
}

func TestResolveDoesNotTakeAFileReplacedAfterItWasJudged(t *testing.T) {
	m := &machine{files: map[string]*program{
		bundled: proven("a"),
		npm:     proven("b"),
	}}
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
	result, err := agents(&machine{files: map[string]*program{npm: file}}, npm).Select(context.Background(), codex.Expected{})
	if err != nil || result.Followup != lacks {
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
		{"a failure", func() { file.refusal = &domain.CodexFailure{Code: codex.ProbeFailed} }, codex.ProbeFailed, 1},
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
	m := &machine{files: map[string]*program{
		bundled: proven("a"),
		picked:  proven("saved"),
	}}
	saved := codex.Expected{
		Path:   picked,
		SHA256: "saved",
	}
	if got := resolved(t, agents(m, bundled), saved); got != picked || !slices.Equal(m.ran, []string{picked}) {
		t.Fatal(got, m.ran)
	}
	m.files[picked] = proven("changed")
	m.ran = nil
	if got := resolved(t, agents(m, bundled), saved); got != bundled || !slices.Equal(m.ran, []string{bundled}) {
		t.Fatal("a changed saved file was taken: ", got, m.ran)
	}
	// A saved one that does not qualify is run once, and its refusal is the first.
	m.files[bundled].refusal = &domain.CodexFailure{Code: codex.ProbeFailed}
	m.files[bundled].identity.Inode = 2
	m.ran = nil
	if got := resolved(t, agents(m, bundled), codex.Expected{
		Path:   bundled,
		SHA256: "a",
	}); got != codex.ProbeFailed || len(m.ran) != 1 {
		t.Fatal(got, m.ran)
	}
}

func TestResolveEndsWithItsCaller(t *testing.T) {
	ctx, leave := context.WithCancel(context.Background())
	leave()
	m := &machine{files: map[string]*program{npm: proven("a")}}
	if _, err := agents(m, npm).Select(ctx, codex.Expected{}); !errors.Is(err, context.Canceled) || len(m.ran) != 0 {
		t.Fatal(err, m.ran)
	}
}

func TestSelectorAnswersWhatResolveAnswers(t *testing.T) {
	var selector capabilityport.CodexSelector = agents(&machine{files: map[string]*program{npm: proven("a")}}, npm)
	probed, err := selector.Select(context.Background(), codex.Expected{})
	if err != nil || probed.Path != npm || probed.SHA256 != "a" {
		t.Fatal(probed, err)
	}
	var failed *domain.CodexFailure
	probed, err = agents(&machine{}).Select(context.Background(), codex.Expected{})
	if !errors.As(err, &failed) || failed.Code != codex.HostNotConfigured || probed.Path != "" {
		t.Fatal(probed, err)
	}
}
