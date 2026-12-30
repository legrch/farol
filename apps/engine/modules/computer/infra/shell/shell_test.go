package shell

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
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
		if selected, reason := Selection(context.Background(), config, fixedClock{}, root, validID); selected != nil || reason != process.RefusalConfinementPolicy {
			t.Fatal(name, "composed a shell")
		}
	}
}

func TestNewKeepsTheNativeRefusal(t *testing.T) {
	raw, launch := launchFixture(t)
	config, err := decodeFixture(raw, launch)
	if err != nil {
		t.Fatal(err)
	}
	config.Support.Compiler = "unsupported"
	state := port.Root{Path: "/Users/fixture/state", Device: "1", Inode: "9"}
	_, err = New(t.Context(), *config, fixedClock{}, state, validID)
	var failure *process.NativeFailure
	if !errors.Is(err, ErrUnavailable) || !errors.As(err, &failure) || failure.Reason != process.RefusalConfinementPolicy {
		t.Fatalf("lost refusal: %v", err)
	}
}
