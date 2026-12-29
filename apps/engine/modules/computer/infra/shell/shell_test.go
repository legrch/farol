package shell

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	nativeprocess "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
)

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

func validID(id string) bool { return id != "" && !strings.ContainsAny(id, "/ ") }

func TestNewDoesNotReplaceMissingSupport(t *testing.T) {
	root := port.Root{Path: "/Users/owner/.farol/computer", Device: "1", Inode: "9"}
	for name, test := range map[string]struct {
		ctx   context.Context
		clock port.Clock
		valid func(string) bool
	}{
		"empty":    {context.Background(), fixedClock{}, validID},
		"no-clock": {context.Background(), nil, validID},
		"no-valid": {context.Background(), fixedClock{}, nil},
	} {
		if f, err := New(test.ctx, Config{RuntimeID: "runtime", Home: "/Users/owner"}, test.clock, root, test.valid); !errors.Is(err, ErrUnavailable) || f != nil {
			t.Fatal(name, "missing support enabled Shell", err)
		}
	}
}

func TestProtectedStateNeedsCanonicalNumericIdentity(t *testing.T) {
	for state, want := range map[port.Root]bool{
		{Path: "/Users/owner/.farol", Device: "1", Inode: "9"}:  true,
		{Path: "relative", Device: "1", Inode: "9"}:             false,
		{Path: "/Users/owner/.farol", Device: "01", Inode: "9"}: false,
		{Path: "/Users/owner/.farol", Device: "1", Inode: "x"}:  false,
		{Path: "/Users/owner/.farol", Device: "1", Inode: "0"}:  false,
	} {
		if got := validProtectedState(state); got != want {
			t.Error(state, got)
		}
	}
}

func TestBashPinIsTheOnlyAcceptedShell(t *testing.T) {
	pin := nativeprocess.ExecutablePin{Path: "/bin/bash", SHA256: strings.Repeat("a", 64)}
	if got, ok := bash(nativeprocess.RootScopedPlatformSupport{Executables: []nativeprocess.ExecutablePin{{Path: "/usr/bin/git"}, pin}}); !ok || got != pin {
		t.Fatal("bash pin not found", got, ok)
	}
	if _, ok := bash(nativeprocess.RootScopedPlatformSupport{Executables: []nativeprocess.ExecutablePin{{Path: "/bin/zsh"}}}); ok {
		t.Fatal("another shell accepted")
	}
}

func TestScratchRefusesWithoutLiveLifetime(t *testing.T) {
	if scratch, err := newScratch(nil); !errors.Is(err, ErrUnavailable) || scratch.Path != "" {
		t.Fatal("missing lifetime allocated scratch")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if scratch, err := newScratch(ctx); !errors.Is(err, ErrUnavailable) || scratch.Path != "" {
		t.Fatal("cancelled lifetime allocated scratch")
	}
}

func TestSelectRefusesBeforeAnyStepWithoutItsParts(t *testing.T) {
	var nilFactory *Factory
	if p, w, err := nilFactory.Select(context.Background(), nil, process.ShellInput{}); p != nil || w != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("a nil factory selected", err)
	}
	f := (&Fixture{Clock: fixedClock{}, Lifetime: context.Background(), Valid: validID}).Factory()
	if p, w, err := f.Select(context.Background(), nil, process.ShellInput{}); p != nil || w != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("a factory without native steps selected", err)
	}
	var _ capability.ShellSelection = f.Select
	_ = authority.RootIdentity{}
}

// Neither an absent nor a refused selection composes a shell. A qualified one
// needs real pinned support, which no unit test supplies.
func TestSelectionIsNoneWithoutQualifiedSupport(t *testing.T) {
	root := port.Root{Path: "/Users/owner/.farol/computer", Device: "1", Inode: "9"}
	for name, config := range map[string]*Config{"absent": nil, "unsupported": {RuntimeID: "runtime", Home: "/Users/owner"}} {
		if Selection(context.Background(), config, fixedClock{}, root, validID) != nil {
			t.Fatal(name, "composed a shell")
		}
	}
}

func TestDiscardScratch(t *testing.T) {
	for _, name := range []string{"empty", "content", "replacement", "link", "different device"} {
		t.Run(name, func(t *testing.T) {
			s, err := scratchIn(context.Background(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			saved := s.Path + "-saved"
			file := filepath.Join(s.Path, "kept")
			switch name {
			case "content":
				if err := os.WriteFile(file, []byte("kept"), 0600); err != nil {
					t.Fatal(err)
				}
			case "replacement", "link":
				if err := os.Rename(s.Path, saved); err != nil {
					t.Fatal(err)
				}
				if name == "link" {
					err = os.Symlink(saved, s.Path)
				} else {
					err = os.Mkdir(s.Path, 0700)
				}
				if err != nil {
					t.Fatal(err)
				}
			case "different device":
				s.Identity.Device = "other"
			}
			s.discard()
			_, err = os.Lstat(s.Path)
			if name == "empty" {
				if !os.IsNotExist(err) {
					t.Fatal("empty scratch retained", err)
				}
			} else if err != nil {
				t.Fatal("unowned or occupied scratch lost", err)
			}
			if name == "content" {
				if data, err := os.ReadFile(file); err != nil || string(data) != "kept" {
					t.Fatal("content changed", err)
				}
			}
		})
	}
}

type scratchLaunch struct {
	client.Selected
	child client.Child
	err   error
}

func (l scratchLaunch) Spawn(context.Context, client.Spawn) (client.Child, error) {
	return l.child, l.err
}

func TestScratchBeforeStart(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		gone bool
	}{
		{"unused", nil, true},
		{"refused", &process.NativeFailure{Reason: process.RefusalAdmissionPolicy}, true},
		{"possible start", &process.NativeFailure{Unknown: true}, false},
		{"unclassified", context.Canceled, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := scratchIn(context.Background(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			l := preparedShell{Selected: scratchLaunch{err: tc.err}, scratch: s}
			if tc.err != nil {
				if child, err := l.Spawn(context.Background(), client.Spawn{}); child != nil || err != tc.err {
					t.Fatal("changed refusal", err)
				}
			}
			l.DiscardUnused()
			if _, err := os.Lstat(s.Path); os.IsNotExist(err) != tc.gone {
				t.Fatal("unexpected scratch lifetime", err)
			}
		})
	}
}

// The fixture supplies supervisor facts. Only the normal case runs a real
// command, without the packaged watchdog or sandbox.
type scratchChild struct {
	client.Child
	done   chan struct{}
	result process.Observation
}

func (c *scratchChild) WaitForCompletion(context.Context) error { <-c.done; return nil }
func (c *scratchChild) Read(context.Context, client.Window) (*process.Observation, error) {
	return &c.result, nil
}

func TestScratchAfterCommand(t *testing.T) {
	for _, name := range []string{"normal", "unknown", "content"} {
		t.Run(name, func(t *testing.T) {
			s, err := scratchIn(context.Background(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			code := 0
			child := &scratchChild{done: make(chan struct{}), result: process.Observation{
				Root: process.RootExited, Waited: true, OutputDrained: true, ExitCode: &code,
				Supervisor: process.SupervisorExited, GroupCleanup: process.CleanupConfirmed, DescendantCleanup: process.CleanupUnverified}}
			if name == "unknown" {
				child.result.Supervisor = process.SupervisorUnknown
			}
			if name == "content" {
				if err := os.WriteFile(filepath.Join(s.Path, "kept"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if name != "normal" {
				close(child.done)
				s.after(child)
				if _, err := os.Stat(s.Path); err != nil {
					t.Fatal("scratch lost", err)
				}
				return
			}
			l := preparedShell{Selected: scratchLaunch{child: child}, scratch: s}
			got, err := l.Spawn(context.Background(), client.Spawn{})
			if got != child || err != nil {
				t.Fatal("changed child", err)
			}
			l.DiscardUnused()
			if _, err := os.Stat(s.Path); err != nil {
				t.Fatal("early removal", err)
			}
			cmd := exec.Command("/bin/sh", "-c", "exit 0")
			cmd.Dir = s.Path
			cmd.Env = []string{"TMPDIR=" + s.Path}
			err = cmd.Run()
			if err != nil {
				child.result.Supervisor = process.SupervisorUnknown
				close(child.done)
				t.Fatal(err)
			}
			code = cmd.ProcessState.ExitCode()
			close(child.done)
			for until := time.Now().Add(time.Second); ; {
				if _, err := os.Lstat(s.Path); os.IsNotExist(err) {
					break
				}
				if time.Now().After(until) {
					t.Fatal("empty scratch retained")
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}
