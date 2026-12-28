//go:build darwin || linux

package probe

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// installed is a stand-in Codex: a script beside the schema that it generates.
type installed struct{ root, name, scratch string }

const (
	printsVersion = `if [ "$1" = --version ]; then echo "codex-cli 0.153.4"; exit; fi`
	generates     = `[ "$*" = "app-server generate-json-schema --experimental --out $5" ] || exit 9; cp -R "$0.schema" "$5"`
)

func install(t *testing.T, files generated, text string) installed {
	t.Helper()
	root := temporary(t)
	must(t, os.MkdirAll(filepath.Join(root, "codex.schema", "v2"), 0o700))
	for name, value := range files {
		raw, err := json.Marshal(value)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(root, "codex.schema", name), raw, 0o600))
	}
	return installed{root, script(t, root, text), filepath.Join(root, "scratch")}
}

func (i installed) probe(ctx context.Context) (codex.Probed, error) {
	return New(i.scratch).Probe(ctx, saved(i.name))
}

// saved is what the settings hold of the file as it is now.
func saved(name string) codex.Selected {
	pinned, err := pin(context.Background(), name)
	if err != nil {
		return codex.Selected{Path: name}
	}
	return codex.Selected{Path: name, SHA256: pinned.sha256}
}

// clean fails while a probe left anything in its scratch root.
func (i installed) clean(t *testing.T) {
	t.Helper()
	if names, err := os.ReadDir(i.scratch); err != nil || len(names) != 0 {
		t.Error("left in the scratch root: ", names, err)
	}
}

func TestProbeProvesTheExecutableItRan(t *testing.T) {
	i := install(t, compatible(t), `env > "$0.environment"; ls -A "$HOME" > "$0.home"; `+printsVersion+"\n"+generates)
	t.Setenv("CODEX_HOME", "/private/profile")
	want := desktop
	pinned, err := pin(context.Background(), i.name)
	must(t, err)
	want.Path, want.SHA256 = i.name, pinned.sha256
	got, err := i.probe(context.Background())
	if err != nil || got != want {
		t.Errorf("%+v %v", got, err)
	}
	i.clean(t)
	environment, err := os.ReadFile(i.name + ".environment")
	must(t, err)
	home, err := os.ReadFile(i.name + ".home")
	must(t, err)
	if !strings.Contains(string(environment), "HOME="+i.scratch+"/probe-") || strings.Contains(string(environment), "CODEX_HOME") || len(home) != 0 {
		t.Errorf("Codex could reach a profile: %s %q", environment, home)
	}
	if again, err := i.probe(context.Background()); err != nil || again != got {
		t.Error("the same executable proved something else: ", again, err)
	}
}

func TestProbeRefusals(t *testing.T) {
	both := printsVersion + "\n" + generates
	withoutTools := func(g generated) { drop(t, g["v2/ThreadStartParams.json"], "properties", "dynamicTools") }
	for name, tc := range map[string]struct {
		text   string
		change func(generated)
		want   codex.Failure
	}{
		"a crash":              {`kill -9 $$`, nil, codex.Failure{Code: codex.ProbeFailed}},
		"a failed schema":      {printsVersion + "\nexit 1", nil, codex.Failure{Code: codex.ProbeFailed}},
		"too much output":      {`while :; do echo xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx; done`, nil, codex.Failure{Code: codex.ProbeFailed}},
		"another program":      {`if [ "$1" = --version ]; then echo "other 1"; exit; fi` + "\n" + generates, nil, codex.Failure{Code: codex.Incompatible, Detail: codex.VersionInvalid}},
		"no schema":            {printsVersion, nil, codex.Failure{Code: codex.Incompatible, Detail: codex.SchemaUnsafe, Version: "0.153.4"}},
		"a linked schema":      {printsVersion + "\n" + `ln -s "$0.schema" "$5"`, nil, codex.Failure{Code: codex.Incompatible, Detail: codex.SchemaUnsafe, Version: "0.153.4"}},
		"an older app server":  {both, withoutTools, codex.Failure{Code: codex.Incompatible, Detail: codex.DynamicToolsLacking, Version: "0.153.4"}},
		"a schema of no files": {printsVersion + "\n" + `mkdir -p "$5/v2"`, nil, codex.Failure{Code: codex.Incompatible, Detail: codex.SchemaUnsafe, Version: "0.153.4"}},
	} {
		files := compatible(t)
		if tc.change != nil {
			tc.change(files)
		}
		i := install(t, files, tc.text)
		got, err := i.probe(context.Background())
		if failed, _ := err.(*codex.Failure); failed == nil || *failed != tc.want || got != (codex.Probed{}) {
			t.Errorf("%s: %+v %#v", name, got, err)
		}
		i.clean(t)
	}
}

func TestProbeWithdrawsTheProofOfAReplacedExecutable(t *testing.T) {
	for name, replace := range map[string]string{
		"other bytes":              `echo "#!/bin/sh" > "$0.new"; chmod 700 "$0.new"; mv "$0.new" "$0"`,
		"the same bytes elsewhere": `cp "$0" "$0.new"; mv "$0.new" "$0"`,
		"another name":             `mv "$0" "$0.old"; ln -s "$0.old" "$0"`,
		"nothing":                  `rm "$0"`,
	} {
		i := install(t, compatible(t), "{\n"+printsVersion+"\n"+generates+"\n"+replace+"\nexit\n}")
		got, err := i.probe(context.Background())
		moved := codex.Witness{Code: codex.TaskSourceChanged}
		if err != nil || got.Handoff != moved || got.Followup != moved || got.Message != (codex.Witness{}) || got.Interrupt != (codex.Witness{}) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

// A file that is not the saved one never runs: it was replaced, and nobody chose
// what is there now.
func TestProbeRunsOnlyTheSavedBytes(t *testing.T) {
	i := install(t, compatible(t), `echo ran >> "$0.ran"; `+printsVersion+"\n"+generates)
	other := saved(i.name)
	other.SHA256 = strings.Repeat("0", 64)
	link := saved(i.name)
	link.Path = filepath.Join(i.root, "link")
	must(t, os.Symlink(i.name, link.Path))
	for name, selected := range map[string]codex.Selected{"other bytes": other, "another canonical path": link} {
		got, err := New(i.scratch).Probe(context.Background(), selected)
		if code(err) != codex.HostRecheck || got != (codex.Probed{}) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		if _, err := os.Lstat(i.name + ".ran"); err == nil {
			t.Fatal(name, ": it ran")
		}
	}
}

// What replaces the file while it says its version is not run for its schema.
func TestProbeDoesNotStartWhatReplacedTheFile(t *testing.T) {
	for name, replace := range map[string]string{
		"other bytes":    `printf '#!/bin/sh\necho ran >> "%s.second"\n' "$0" > "$0.new"; chmod 700 "$0.new"; mv "$0.new" "$0"`,
		"the same bytes": `cp "$0" "$0.new"; mv "$0.new" "$0"`,
	} {
		i := install(t, compatible(t), "{\n"+`if [ "$1" = --version ]; then echo "codex-cli 0.153.4"; `+replace+"; exit; fi\n"+
			`echo ran >> "$0.second"`+"\n"+generates+"\nexit\n}")
		got, err := i.probe(context.Background())
		if code(err) != codex.HostRecheck || got != (codex.Probed{}) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		if _, err := os.Lstat(i.name + ".second"); err == nil {
			t.Error(name, ": the second run started")
		}
		i.clean(t)
	}
}

func TestProbeKeepsAnOrdinaryCodexWithoutHandoff(t *testing.T) {
	files := compatible(t)
	drop(t, files["v2/ProjectListResponse.json"], "definitions", "Project")
	got, err := install(t, files, printsVersion+"\n"+generates).probe(context.Background())
	lacking := codex.Witness{Code: codex.HandoffLacking}
	if err != nil || got.Version != "0.153.4" || got.Handoff != lacking || got.Followup != lacking || got.Message != (codex.Witness{}) {
		t.Errorf("%+v %v", got, err)
	}
}

func TestProbeIsBoundedAndCancelled(t *testing.T) {
	const waits = `echo $$ > "$0.notes"; while :; do sleep 0.05; done`
	i := install(t, nil, waits)
	slow := New(i.scratch)
	slow.version.time = 300 * time.Millisecond
	if _, err := slow.Probe(context.Background(), saved(i.name)); code(err) != codex.ProbeFailed {
		t.Error("slow: ", err)
	}
	left(t, i.name+".notes")
	i.clean(t)

	i = install(t, compatible(t), printsVersion+"\n"+waits)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Lstat(i.name + ".notes"); err == nil {
				cancel()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	started := time.Now()
	if _, err := i.probe(ctx); code(err) != codex.ProbeFailed || time.Since(started) > 5*time.Second {
		t.Error("cancelled: ", err, time.Since(started))
	}
	left(t, i.name+".notes")
	i.clean(t)
	if _, err := i.probe(ctx); code(err) != codex.ProbeFailed {
		t.Error("cancelled before: ", err)
	}
}

func TestProbeSweepsOnlyWhatIsAbandoned(t *testing.T) {
	i := install(t, compatible(t), printsVersion+"\n"+generates)
	old := time.Now().Add(-abandoned - time.Hour)
	for _, name := range []string{"probe-old", "probe-new", "other"} {
		must(t, os.MkdirAll(filepath.Join(i.scratch, name), 0o700))
		if name != "probe-new" {
			must(t, os.Chtimes(filepath.Join(i.scratch, name), old, old))
		}
	}
	if _, err := i.probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	names, _ := os.ReadDir(i.scratch)
	if len(names) != 2 || names[0].Name() != "other" || names[1].Name() != "probe-new" {
		t.Error(names)
	}
}

func TestProbeRefusesAnotherScratchRoot(t *testing.T) {
	i := install(t, compatible(t), printsVersion+"\n"+generates)
	link := filepath.Join(i.root, "link")
	must(t, os.Symlink(i.root, link))
	for _, root := range []string{link, "relative", ""} {
		if _, err := New(root).Probe(context.Background(), saved(i.name)); code(err) != codex.ProbeFailed {
			t.Errorf("%q: %v", root, err)
		}
	}
	if _, err := New(i.scratch).Probe(context.Background(), codex.Selected{Path: "codex"}); code(err) != codex.SelectionInvalid {
		t.Error("a relative name: ", err)
	}
}

func TestPickProvesWhatANameLeadsTo(t *testing.T) {
	i := install(t, compatible(t), `echo "$PATH" > "$0.path"; `+printsVersion+"\n"+generates)
	link := filepath.Join(i.root, "bin")
	must(t, os.Mkdir(link, 0o700))
	link = filepath.Join(link, "codex")
	must(t, os.Symlink(i.name, link))
	want := desktop
	want.Path, want.SHA256 = i.name, saved(i.name).SHA256
	for _, expected := range []*codex.Expected{nil, {Path: want.Path, SHA256: want.SHA256}} {
		if got, err := New(i.scratch).Pick(context.Background(), link, expected); err != nil || got != want {
			t.Errorf("%+v %v", got, err)
		}
	}
	i.clean(t)
	searched, err := os.ReadFile(i.name + ".path")
	must(t, err)
	if !strings.HasPrefix(string(searched), i.root+":") {
		t.Error("its own folder is not searched first: ", string(searched))
	}
}

func TestPickRefusesBeforeAnythingRuns(t *testing.T) {
	i := install(t, compatible(t), `echo ran >> "$0.ran"; `+printsVersion+"\n"+generates)
	sum := saved(i.name).SHA256
	writable := filepath.Join(i.root, "writable")
	must(t, os.WriteFile(writable, []byte("bytes"), 0o700))
	must(t, os.Chmod(writable, 0o777))
	gone, leave := context.WithCancel(context.Background())
	leave()
	for name, tc := range map[string]struct {
		ctx      context.Context
		name     string
		expected *codex.Expected
		want     string
	}{
		"other bytes":   {context.Background(), i.name, &codex.Expected{Path: i.name, SHA256: strings.Repeat("0", 64)}, codex.CandidateStale},
		"another file":  {context.Background(), i.name, &codex.Expected{Path: writable, SHA256: sum}, codex.CandidateStale},
		"a relative":    {context.Background(), "codex", nil, codex.SelectionInvalid},
		"writable":      {context.Background(), writable, nil, codex.ExecutableUnsafe},
		"a caller gone": {gone, i.name, nil, codex.ProbeFailed},
	} {
		got, err := New(i.scratch).Pick(tc.ctx, tc.name, tc.expected)
		if code(err) != tc.want || got != (codex.Probed{}) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	if _, err := os.Lstat(i.name + ".ran"); err == nil {
		t.Fatal("it ran")
	}
}

func TestPickRunsOnlyWhatItReadAndProvesOnlyWhatStayed(t *testing.T) {
	i := install(t, compatible(t), "{\n"+`if [ "$1" = --version ]; then echo "codex-cli 0.153.4"; cp "$0" "$0.new"; mv "$0.new" "$0"; exit; fi`+
		"\n"+`echo ran >> "$0.second"`+"\n"+generates+"\nexit\n}")
	if _, err := New(i.scratch).Pick(context.Background(), i.name, nil); code(err) != codex.ProbeFailed {
		t.Error("replaced before its schema: ", err)
	}
	if _, err := os.Lstat(i.name + ".second"); err == nil {
		t.Error("the second run started")
	}

	// The picked link is led elsewhere, to the same bytes, while its file runs.
	i = install(t, compatible(t), printsVersion+"\n"+generates+"\n"+`cp "$0" "$0.other"; ln -sf "$0.other" "$0.link"`)
	must(t, os.Symlink(i.name, i.name+".link"))
	got, err := New(i.scratch).Pick(context.Background(), i.name+".link", nil)
	if moved := (codex.Witness{Code: codex.TaskSourceChanged}); err != nil || got.Handoff != moved || got.Followup != moved || got.Message != (codex.Witness{}) {
		t.Errorf("%+v %v", got, err)
	}
}

func TestProbeKeepsTheBaselineWhereATaskSourceCannotBeRead(t *testing.T) {
	for text, want := range map[string]string{
		`rm "$5/v2/ProjectListParams.json"`: codex.SchemaUnsafe,
		`mv "$5/v2/ProjectListParams.json" "$5/v2/kept"; ln -s kept "$5/v2/ProjectListParams.json"`: codex.SchemaUnsafe,
		`echo "{invalid" > "$5/v2/ProjectListParams.json"`:                                          codex.SchemaInvalid,
		`echo "{}" > "$5/v2/ProjectListParams.json"`:                                                codex.HandoffLacking,
	} {
		got, err := install(t, compatible(t), printsVersion+"\n"+generates+"\n"+text).probe(context.Background())
		refused := codex.Witness{Code: want}
		if err != nil || got.SchemaSHA256 != desktop.SchemaSHA256 || got.Handoff != refused || got.Followup != refused || got.Message != (codex.Witness{}) {
			t.Errorf("%s: %+v %v", text, got, err)
		}
	}
}

func TestProbeSweepFollowsNoLinkAndGoesOnPastAStuckFolder(t *testing.T) {
	i := install(t, compatible(t), printsVersion+"\n"+generates)
	old := time.Now().Add(-abandoned - time.Hour)
	outside, stuck := filepath.Join(i.root, "outside"), filepath.Join(i.scratch, "probe-stuck")
	for _, name := range []string{outside, stuck} {
		must(t, os.MkdirAll(filepath.Join(name, "schema"), 0o700))
		must(t, os.WriteFile(filepath.Join(name, "schema", "v2.json"), []byte("{}"), 0o600))
		must(t, os.Chtimes(name, old, old))
	}
	must(t, os.Symlink(outside, filepath.Join(i.scratch, "probe-linked")))
	must(t, os.Chmod(filepath.Join(stuck, "schema"), 0o500))
	defer os.Chmod(filepath.Join(stuck, "schema"), 0o700)
	if _, err := i.probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "schema", "v2.json")); err != nil {
		t.Error("the sweep followed a link: ", err)
	}
	if names, _ := os.ReadDir(i.scratch); len(names) != 2 {
		t.Error(names)
	}
}
