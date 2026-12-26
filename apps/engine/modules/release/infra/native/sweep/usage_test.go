//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/pkg/limit"
)

func TestEveryOpenNameAndCommandLineIsListed(t *testing.T) {
	open := []byte("p7\nfcwd\nn/\nf4\nn/p/one\np42\nn/p/two\n")
	paths, err := listed(open, []byte("Farol --type=gpu\n/usr/bin/other\n"), 42)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/", "/p/one", "/p/two", "Farol --type=gpu", "/usr/bin/other"} {
		if !slices.Contains(paths, want) {
			t.Error(want, "is missing")
		}
	}
	// A listing without this process is not whole.
	if paths, err := listed(open, nil, 421); paths != nil || !errors.Is(err, errIncomplete) {
		t.Error(paths, err)
	}
}

func TestAToolEndsWithTheCore(t *testing.T) {
	if got, err := output(exec.CommandContext(t.Context(), "/bin/echo", "one")); err != nil || string(got) != "one\n" {
		t.Error(string(got), err)
	}
	if _, err := output(exec.CommandContext(t.Context(), "/bin/sh", "-c", "exit 3")); err == nil {
		t.Error("a failure is not said")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	began := time.Now()
	if _, err := output(exec.CommandContext(ctx, "/bin/sleep", "60")); err == nil || time.Since(began) > 30*time.Second {
		t.Error("it went on", err)
	}
	// What it started has its output open, and lives.
	ctx, cancel = context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	began = time.Now()
	if _, err := output(exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 20 & wait")); err == nil || time.Since(began) > 10*time.Second {
		t.Error("it went on", err)
	}
	if data, err := output(exec.CommandContext(t.Context(), "/bin/cat", "/dev/zero")); data != nil || !errors.Is(err, limit.ErrTooLarge) {
		t.Error("an endless listing", len(data), err)
	}
}

func TestNothingGoesWhenTheProcessesCannotBeListed(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	h.system.used = func(context.Context, string) ([]string, error) { return nil, errIncomplete }
	if kept := h.start(running); !said(kept, "previous.app", errProcesses) {
		t.Error(kept)
	}
	h.wantImages(one + "/previous.app")
}
