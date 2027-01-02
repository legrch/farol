//go:build darwin || linux

package probe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestPickProvesWhatANameLeadsTo(t *testing.T) {
	i := install(t, compatible(t), `echo "$PATH" > "$0.path"; `+printsVersion+"\n"+generates)
	link := filepath.Join(i.root, "bin")
	must(t, os.Mkdir(link, 0o700))
	link = filepath.Join(link, "codex")
	must(t, os.Symlink(i.name, link))
	want := desktop
	want.Path, want.SHA256 = i.name, saved(i.name).SHA256
	want.Interrupt = codex.Witness{Code: codex.InterruptLacking}
	for _, expected := range []*codex.Expected{nil, {Path: want.Path, SHA256: want.SHA256}} {
		if got, err := New(i.scratch).Pick(context.Background(), clientport.PickParams{
			Name:     link,
			Expected: expected,
		}); err != nil || got != want {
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
		"other bytes": {context.Background(), i.name, &codex.Expected{
			Path:   i.name,
			SHA256: strings.Repeat("0", 64),
		}, codex.CandidateStale},
		"another file": {context.Background(), i.name, &codex.Expected{
			Path:   writable,
			SHA256: sum,
		}, codex.CandidateStale},
		"a relative":    {context.Background(), "codex", nil, codex.SelectionInvalid},
		"writable":      {context.Background(), writable, nil, codex.ExecutableUnsafe},
		"a caller gone": {gone, i.name, nil, codex.ProbeFailed},
	} {
		got, err := New(i.scratch).Pick(tc.ctx, clientport.PickParams{
			Name:     tc.name,
			Expected: tc.expected,
		})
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
	if _, err := New(i.scratch).Pick(context.Background(), clientport.PickParams{
		Name:     i.name,
		Expected: nil,
	}); code(err) != codex.ProbeFailed {
		t.Error("replaced before its schema: ", err)
	}
	if _, err := os.Lstat(i.name + ".second"); err == nil {
		t.Error("the second run started")
	}

	// The picked link is led elsewhere, to the same bytes, while its file runs.
	i = install(t, compatible(t), printsVersion+"\n"+generates+"\n"+`cp "$0" "$0.other"; ln -sf "$0.other" "$0.link"`)
	must(t, os.Symlink(i.name, i.name+".link"))
	got, err := New(i.scratch).Pick(context.Background(), clientport.PickParams{
		Name:     i.name + ".link",
		Expected: nil,
	})
	if moved := (codex.Witness{Code: codex.TaskSourceChanged}); err != nil || got.Handoff != moved || got.Followup != moved || got.Message != (codex.Witness{}) {
		t.Errorf("%+v %v", got, err)
	}
}
