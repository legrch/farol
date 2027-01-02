//go:build darwin || linux

package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var quick = limits{
	time:   10 * time.Second,
	output: 1 << 10,
	grace:  300 * time.Millisecond,
}

// script writes an executable. No other test may fork while it is open, or Linux
// refuses to run it.
func script(t *testing.T, directory, text string) string {
	t.Helper()
	name := filepath.Join(directory, "codex")
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	must(t, os.WriteFile(name, []byte("#!/bin/sh\n"+text+"\n"), 0o700))
	return name
}

// left fails while a process that a script noted down is still there.
func left(t *testing.T, notes string) {
	t.Helper()
	raw, err := os.ReadFile(notes)
	must(t, err)
	for _, line := range strings.Fields(string(raw)) {
		process, err := strconv.Atoi(line)
		must(t, err)
		if err := syscall.Kill(process, 0); !errors.Is(err, syscall.ESRCH) {
			t.Error("process ", process, " is still there: ", err)
		}
	}
}

func TestRunAnswersOnlyAnEndThatWasGood(t *testing.T) {
	root := temporary(t)
	environment := []string{"PATH=/usr/bin:/bin", "ONLY=this"}
	for name, tc := range map[string]struct {
		text string
		want string
		good bool
	}{
		"good":             {`echo "$1 $ONLY $PWD"`, "one this " + root + "\n", true},
		"silent":           {`:`, "", true},
		"a failure":        {`echo said; exit 3`, "", false},
		"a crash":          {`kill -9 $$`, "", false},
		"too much":         {`while :; do echo xxxxxxxxxxxxxxxx; done`, "", false},
		"too much trouble": {`while :; do echo xxxxxxxxxxxxxxxx >&2; done`, "", false},
	} {
		got, err := run(context.Background(), root, environment, quick, script(t, root, tc.text), "one")
		if string(got) != tc.want || (err == nil) != tc.good {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	if _, err := run(context.Background(), root, environment, quick, filepath.Join(root, "nothing")); err == nil {
		t.Error("nothing ran")
	}
}

func TestRunEndsEverythingItStarted(t *testing.T) {
	root := temporary(t)
	notes := filepath.Join(root, "notes")
	// Both ignore the request to end, so only the kill of the whole group ends them.
	const stubborn = `trap '' TERM; (trap '' TERM; while :; do sleep 0.05; done) & echo $! > notes; echo $$ >> notes; `
	bounded := quick
	bounded.time = 400 * time.Millisecond
	started := time.Now()
	if _, err := run(context.Background(), root, []string{"PATH=/usr/bin:/bin"}, bounded, script(t, root, stubborn+`while :; do sleep 0.05; done`)); err == nil {
		t.Error("a run beyond its time was good")
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Error("the bound took ", took)
	}
	left(t, notes)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	if _, err := run(ctx, root, []string{"PATH=/usr/bin:/bin"}, quick, script(t, root, stubborn+`while :; do sleep 0.05; done`)); err == nil {
		t.Error("a cancelled run was good")
	}
	left(t, notes)
	if _, err := run(ctx, root, nil, quick, script(t, root, `echo ran > ran`)); !errors.Is(err, context.Canceled) {
		t.Error("cancelled before: ", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "ran")); err == nil {
		t.Error("it ran after it was cancelled")
	}

	// A leader that ends well leaves nobody behind either.
	if _, err := run(context.Background(), root, []string{"PATH=/usr/bin:/bin"}, quick, script(t, root, stubborn+`exit 0`)); err != nil {
		t.Error("a good leader: ", err)
	}
	left(t, notes)
}
