package recovery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/recovery"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

const (
	devRoot = "/private/tmp/Farol Dev/farol-state/go-core"
	build   = "build-1"
)

func flags(root string) []string {
	return []string{"--profile", "p1", "--profile-root", root, "--profile-device", "1", "--profile-inode", "2", "--expected-build", build}
}

// clock counts its reads and returns one fixed instant.
type clock struct {
	at    time.Time
	reads int
}

func (c *clock) now() time.Time { c.reads++; return c.at }

func TestInspectRefusesInvalidFlagsAndSelectionsBeforeTheDeadline(t *testing.T) {
	// The clock must never be read, so its instant is irrelevant.
	c := &clock{at: time.Now()}
	d := Dependencies{BuildID: build, Now: c.now, Inspect: func(context.Context, recovery.InspectCommand) (*recovery.InspectResult, error) {
		t.Fatal("refused input reached the service")
		return nil, nil
	}}
	var out, diagnostics bytes.Buffer
	if code := RunInspect(d, flags(devRoot)[:8], bytes.NewBufferString(`{}`), &out, &diagnostics); code != 2 || diagnostics.String() != "EMPTY_RECOVERY_INSPECTION_INPUT_INVALID\n" || out.Len() != 0 {
		t.Fatalf("invalid flags = %d, %q", code, diagnostics.String())
	}
	selections := []string{``, `{"ownerID":"x"}`, `{"Profile":{"ProfileID":"p1"}}`, `{} {}`}
	for _, raw := range malformedSelections(selectionDigests) {
		selections = append(selections, raw)
	}
	for _, raw := range selections {
		diagnostics.Reset()
		if code := RunInspect(d, flags(devRoot), bytes.NewBufferString(raw), &out, &diagnostics); code != 2 || diagnostics.Len() != 0 || out.Len() != 0 {
			t.Fatalf("selection %s = %d, %q", raw, code, diagnostics.String())
		}
	}
	if c.reads != 0 {
		t.Fatalf("the deadline started before parsing finished (%d reads)", c.reads)
	}
}

func TestInspectStartsItsDeadlineAfterParsingAndWritesTheSummaryInsideTheClaims(t *testing.T) {
	// The service runs under a real deadline, so the clock is the real start.
	start := time.Now()
	c := &clock{at: start}
	var got recovery.InspectCommand
	d := Dependencies{BuildID: build, Now: c.now, Inspect: func(ctx context.Context, cmd recovery.InspectCommand) (*recovery.InspectResult, error) {
		if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(start.Add(Timeout)) || c.reads != 1 {
			t.Fatalf("deadline %v, %v after %d reads", deadline, ok, c.reads)
		}
		got = cmd
		v := store.EmptyRecoveryInspection{HandoffSteps: 2, Access: domainrecovery.ComputerAccessInspection{Digest: [32]byte{1}}, InterruptedRetained: &domainrecovery.ComputerInterruptedInspection{Retained: [5]domainrecovery.ComputerRetainedRecord{{Key: "k", SHA256: "s"}}}}
		v.Plan.Selection.Current.BackendGeneration = "g"
		return &recovery.InspectResult{}, cmd.Visit(v)
	}}
	var out, diagnostics bytes.Buffer
	if code := RunInspect(d, flags(devRoot), bytes.NewBufferString(`{"OwnerID":"owner"}`), &out, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("Inspect = %d, %q", code, diagnostics.String())
	}
	if got.Input.OwnerID != "owner" || got.Input.Profile != (domainrecovery.RecoveryProfile{ProfileID: "p1", Root: devRoot, Device: 1, Inode: 2}) {
		t.Fatalf("selection = %+v", got.Input)
	}
	want := `{"schema":"farol-empty-recovery-inspection/1","inspectionBuildId":"build-1","profileId":"p1","observedChatGeneration":"g","chatHandoffSha256":"0000000000000000000000000000000000000000000000000000000000000000","chatLifecycleSha256":"0000000000000000000000000000000000000000000000000000000000000000","computerAccessSha256":"0100000000000000000000000000000000000000000000000000000000000000","emptyHandoffSteps":2,"retainedMutationResults":[{"key":"k","sha256":"s"},{"key":"","sha256":""},{"key":"","sha256":""},{"key":"","sha256":""},{"key":"","sha256":""}],"recoveryAuthorized":false}` + "\n"
	if out.String() != want {
		t.Fatalf("summary\n got %s\nwant %s", out.String(), want)
	}
}

func TestInspectProjectsEachRetainedVariant(t *testing.T) {
	record := domainrecovery.ComputerRetainedRecord{Key: "a", SHA256: "1"}
	for name, c := range map[string]struct {
		v     store.EmptyRecoveryInspection
		count int
	}{
		"settled":     {store.EmptyRecoveryInspection{Retained: domainrecovery.ComputerSettledInspection{Retained: [2]domainrecovery.ComputerRetainedRecord{record}}}, 2},
		"interrupted": {store.EmptyRecoveryInspection{InterruptedRetained: &domainrecovery.ComputerInterruptedInspection{Retained: [5]domainrecovery.ComputerRetainedRecord{record}}}, 5},
		"preserved":   {store.EmptyRecoveryInspection{PreservedRetained: &domainrecovery.ComputerPreservedInspection{Retained: []domainrecovery.ComputerRetainedRecord{record}}}, 1},
		"empty":       {store.EmptyRecoveryInspection{EmptyRetained: &domainrecovery.ComputerEmptyInspection{}}, 0},
	} {
		got := project(build, "p1", c.v).Retained
		if len(got) != c.count || got == nil || c.count > 0 && got[0] != (retained{"a", "1"}) {
			t.Errorf("%s: retained = %#v", name, got)
		}
	}
}

func TestInspectMapsRefusalsAndDeliveryFailuresToExitOne(t *testing.T) {
	refused := errors.New("refused")
	for name, c := range map[string]struct {
		out     io.Writer
		inspect func(context.Context, recovery.InspectCommand) (*recovery.InspectResult, error)
	}{
		"refused": {&bytes.Buffer{}, func(context.Context, recovery.InspectCommand) (*recovery.InspectResult, error) {
			return nil, refused
		}},
		"short write": {shortWriter{5}, func(_ context.Context, cmd recovery.InspectCommand) (*recovery.InspectResult, error) {
			return nil, cmd.Visit(store.EmptyRecoveryInspection{})
		}},
		"expired": {&bytes.Buffer{}, func(context.Context, recovery.InspectCommand) (*recovery.InspectResult, error) {
			return &recovery.InspectResult{}, nil
		}},
	} {
		at := time.Now()
		if name == "expired" {
			at = time.Unix(0, 0)
		}
		d := Dependencies{BuildID: build, Now: func() time.Time { return at }, Inspect: c.inspect}
		var diagnostics bytes.Buffer
		if code := RunInspect(d, flags(devRoot), bytes.NewBufferString(`{}`), c.out, &diagnostics); code != 1 || diagnostics.String() != "EMPTY_RECOVERY_INSPECTION_REFUSED\n" {
			t.Errorf("%s: exit %d, %q", name, code, diagnostics.String())
		}
	}
}

func TestNewInspectIsTheInspectCommand(t *testing.T) {
	command := NewInspect(Dependencies{BuildID: build, Now: time.Now})
	var diagnostics bytes.Buffer
	if command.Name != "inspect-empty-recovery" || command.Run(nil, io.NopCloser(&bytes.Buffer{}), nil, &diagnostics) != 2 || diagnostics.String() != "EMPTY_RECOVERY_INSPECTION_INPUT_INVALID\n" {
		t.Fatalf("command %q, %q", command.Name, diagnostics.String())
	}
}
