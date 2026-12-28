package install

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	installapp "github.com/legrch/farol/apps/engine/modules/release/app/services/install"
)

// These tests pin the behavior carried over from the former boot
// implementation: runInstallReleaseSwap (lines 47-64) and the success line of
// installReleaseSwap (line 245) in boot/installrelease.go, which this adapter
// replaced; read it with `git show 1dd56e3c:boot/installrelease.go`.

type swapSpy struct {
	calls    int
	cmd      installapp.SwapCommand
	deadline time.Time
	bounded  bool
	err      error
	ahead    string
	aheadEnd time.Time
	aheadErr error
	until    time.Time
}

func (s *swapSpy) writeAhead(staged string, until time.Time) error {
	s.ahead, s.until = staged, until
	time.Sleep(10 * time.Millisecond)
	s.aheadEnd = time.Now()
	return s.aheadErr
}

func (s *swapSpy) swap(ctx context.Context, cmd installapp.SwapCommand) (*installapp.SwapResult, error) {
	s.calls++
	s.cmd = cmd
	s.deadline, s.bounded = ctx.Deadline()
	if s.err != nil {
		return nil, s.err
	}
	return &installapp.SwapResult{}, nil
}

// untouched fails the test if the command reads or closes standard input.
type untouched struct{ t *testing.T }

func (u untouched) Read([]byte) (int, error) { u.t.Fatal("stdin read"); return 0, nil }
func (u untouched) Close() error             { u.t.Fatal("stdin closed"); return nil }

type output struct {
	bytes.Buffer
	err    error
	closes int
}

func (o *output) Write(p []byte) (int, error) {
	if o.err != nil {
		return 0, o.err
	}
	return o.Buffer.Write(p)
}
func (o *output) Close() error { o.closes++; return nil }

const usage = "Usage of run-install-release-swap:\n" +
	"  -evidence string\n    \tprivate attempt evidence\n" +
	"  -installed string\n    \tcanonical installation slot\n" +
	"  -manifest string\n    \tverified release manifest\n" +
	"  -staged-app string\n    \tprivate staged bundle\n"

func flags(evidence string) []string {
	return []string{"--staged-app", filepath.Join(evidence, "staged.app"), "--manifest", filepath.Join(evidence, "farol-release.json"), "--installed", "/Applications/Farol.app", "--evidence", evidence}
}

func run(t *testing.T, spy *swapSpy, out *output, args ...string) (int, string) {
	t.Helper()
	var diagnostics bytes.Buffer
	code := New(Dependencies{Swap: spy.swap, WriteAhead: spy.writeAhead}).Run(args, untouched{t}, out, &diagnostics)
	if out.closes != 0 {
		t.Fatal("stdout closed")
	}
	return code, diagnostics.String()
}

func TestNewNamesTheCommand(t *testing.T) {
	spy := &swapSpy{}
	command := New(Dependencies{Swap: spy.swap, WriteAhead: spy.writeAhead})
	if command.Name != "run-install-release-swap" || command.Run == nil {
		t.Fatalf("command = %q", command.Name)
	}
}

// L55-58: every input rule exits 2 with INSTALL_INPUT_INVALID before any swap.
func TestRunRefusesInvalidInput(t *testing.T) {
	evidence := "/private/tmp/farol-evidence"
	valid := flags(evidence)
	replace := func(flag, value string) []string {
		args := append([]string(nil), valid...)
		for i := 0; i < len(args); i += 2 {
			if args[i] == flag {
				args[i+1] = value
			}
		}
		return args
	}
	for _, tc := range []struct {
		name        string
		args        []string
		diagnostics string
	}{
		{"bare", nil, "INSTALL_INPUT_INVALID\n"},
		{"extra", []string{"unexpected"}, "INSTALL_INPUT_INVALID\n"},
		{"unknown flag", []string{"--unknown"}, "flag provided but not defined: -unknown\n" + usage + "INSTALL_INPUT_INVALID\n"},
		{"positional argument", append(append([]string(nil), valid...), "extra"), "INSTALL_INPUT_INVALID\n"},
		{"other slot", replace("--installed", "/Applications/Farol Dev.app"), "INSTALL_INPUT_INVALID\n"},
		{"relative slot", replace("--installed", "Farol.app"), "INSTALL_INPUT_INVALID\n"},
		{"empty evidence", []string{"--staged-app", "staged.app", "--manifest", "farol-release.json", "--installed", "/Applications/Farol.app", "--evidence", ""}, "INSTALL_INPUT_INVALID\n"},
		{"staged outside evidence", replace("--staged-app", "/private/tmp/other/staged.app"), "INSTALL_INPUT_INVALID\n"},
		{"staged other name", replace("--staged-app", filepath.Join(evidence, "Farol.app")), "INSTALL_INPUT_INVALID\n"},
		{"manifest outside evidence", replace("--manifest", "/private/tmp/other/farol-release.json"), "INSTALL_INPUT_INVALID\n"},
		{"manifest other name", replace("--manifest", filepath.Join(evidence, "manifest.json")), "INSTALL_INPUT_INVALID\n"},
		{"missing staged", valid[2:], "INSTALL_INPUT_INVALID\n"},
		{"help", []string{"-h"}, usage + "INSTALL_INPUT_INVALID\n"},
		{"flag without value", []string{"--evidence"}, "flag needs an argument: -evidence\n" + usage + "INSTALL_INPUT_INVALID\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spy := &swapSpy{}
			out := &output{}
			code, diagnostics := run(t, spy, out, tc.args...)
			if code != 2 || out.Len() != 0 || diagnostics != tc.diagnostics || spy.calls != 0 || spy.ahead != "" {
				t.Fatalf("code=%d stdout=%q diagnostics=%q calls=%d, want 2, nothing and %q", code, out.String(), diagnostics, spy.calls, tc.diagnostics)
			}
		})
	}
}

// L59-63, L245: valid flags run one swap with exactly those paths; success
// exits 0 with the success line and nothing on diagnostics.
func TestRunCompletes(t *testing.T) {
	spy := &swapSpy{}
	out := &output{}
	evidence := "/private/tmp/farol-evidence/"
	start := time.Now()
	code, diagnostics := run(t, spy, out, flags(evidence)...)
	if code != 0 || out.String() != "Native installation placement completed\n" || diagnostics != "" || spy.calls != 1 {
		t.Fatalf("code=%d stdout=%q diagnostics=%q calls=%d", code, out.String(), diagnostics, spy.calls)
	}
	want := installapp.SwapCommand{Staged: "/private/tmp/farol-evidence/staged.app", Manifest: "/private/tmp/farol-evidence/farol-release.json", Installed: "/Applications/Farol.app", Evidence: evidence}
	if spy.cmd != want {
		t.Fatalf("command = %+v, want %+v", spy.cmd, want)
	}
	// L70: the swap runs under the 45 second deadline created when it starts.
	if installapp.Timeout != 45*time.Second || !spy.bounded || spy.deadline.Before(start.Add(installapp.Timeout)) || spy.deadline.After(time.Now().Add(installapp.Timeout)) {
		t.Fatalf("deadline = %v bounded=%t, want start+%v", spy.deadline, spy.bounded, installapp.Timeout)
	}
	// Writing the staged tree out can take most of the limit: it comes first.
	if !strings.HasSuffix(spy.ahead, "/staged.app") || spy.deadline.Add(-installapp.Timeout).Before(spy.aheadEnd) {
		t.Fatalf("written ahead %q until %v, limit started %v", spy.ahead, spy.aheadEnd, spy.deadline.Add(-installapp.Timeout))
	}
	// The write has a limit of its own, far longer than the swap's.
	if installapp.WriteAheadTimeout != 10*time.Minute || spy.until.Before(start.Add(installapp.WriteAheadTimeout)) || spy.until.After(spy.aheadEnd.Add(installapp.WriteAheadTimeout)) {
		t.Fatalf("write-ahead limit = %v, want start+%v", spy.until, installapp.WriteAheadTimeout)
	}
}

// L245: the success line is best effort; a failed write keeps exit 0.
func TestRunSuccessLineIsBestEffort(t *testing.T) {
	spy := &swapSpy{}
	out := &output{err: errors.New("broken pipe")}
	code, diagnostics := run(t, spy, out, flags("/private/tmp/e")...)
	if code != 0 || diagnostics != "" || spy.calls != 1 {
		t.Fatalf("code=%d diagnostics=%q calls=%d", code, diagnostics, spy.calls)
	}
}

// L59-62: a refused or unknown swap exits 1 with its error text and a newline
// on diagnostics and nothing on stdout.
func TestRunReportsTheSwapError(t *testing.T) {
	for _, text := range []string{"INSTALL_TARGET_BACKEND_REQUIRED", "INSTALL_SWAP_OUTCOME_UNKNOWN_OR_REFUSED: move_uncertain"} {
		spy := &swapSpy{err: errors.New(text)}
		out := &output{}
		code, diagnostics := run(t, spy, out, flags("/private/tmp/e")...)
		if code != 1 || out.Len() != 0 || diagnostics != text+"\n" || spy.calls != 1 {
			t.Fatalf("code=%d stdout=%q diagnostics=%q", code, out.String(), diagnostics)
		}
	}
}

// The tree did not reach the disk, and a later flush may not say so again.
func TestRunStopsWhenTheStagedTreeCannotBeWritten(t *testing.T) {
	spy := &swapSpy{aheadErr: errors.New("input/output error")}
	out := &output{}
	code, diagnostics := run(t, spy, out, flags("/private/tmp/farol-evidence")...)
	if code != 1 || spy.calls != 0 || out.Len() != 0 || diagnostics != "INSTALL_SWAP_UNAVAILABLE\n" {
		t.Fatalf("code=%d calls=%d stdout=%q diagnostics=%q", code, spy.calls, out.String(), diagnostics)
	}
}
