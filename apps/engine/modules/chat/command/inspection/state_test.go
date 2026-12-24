package inspection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func stateArgs() []string {
	return []string{"--profile", "profile", "--profile-root", "/private/tmp/inspection-only", "--profile-device", "1", "--profile-inode", "9007199254740993", "--expected-build", build}
}

func TestStateRejectsCrossedInputBeforeSelection(t *testing.T) {
	for _, kind := range []string{"missing", "duplicate", "unknown", "build", "device", "inode", "zero", "root", "profile", "overflow", "no-service"} {
		t.Run(kind, func(t *testing.T) {
			args := stateArgs()
			switch kind {
			case "missing":
				args = args[:len(args)-1]
			case "duplicate":
				args[8], args[9] = "--profile", "other"
			case "unknown":
				args[0] = "--home"
			case "build":
				args[9] += "-other"
			case "device":
				args[5] = "01"
			case "inode":
				args[7] = "+1"
			case "zero":
				args[7] = "0"
			case "root":
				args[3] = "/private/tmp/a/../b"
			case "profile":
				args[1] = ""
			case "overflow":
				args[7] = "18446744073709551616"
			}
			calls := 0
			d := dependencies()
			d.Now = func() time.Time { t.Fatal("the deadline started before parsing finished"); return time.Time{} }
			if kind != "no-service" {
				d.State = func(context.Context, inspection.StateQuery) (*inspection.StateResult, error) {
					calls++
					return nil, nil
				}
			}
			var out, diagnostic bytes.Buffer
			code := RunState(d, args, &out, &diagnostic)
			if code != 2 || calls != 0 || out.Len() != 0 || diagnostic.String() != "NATIVE_STATE_INSPECTION_INPUT_INVALID\n" {
				t.Fatal("invalid input reached selection or exposed details", code, calls)
			}
		})
	}
}

func TestStateRetainsExactMetadataWithoutRecoveryAuthority(t *testing.T) {
	var out, diagnostic bytes.Buffer
	calls := 0
	d := dependencies()
	d.State = func(ctx context.Context, q inspection.StateQuery) (*inspection.StateResult, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok || q.Profile != (recovery.RecoveryProfile{ProfileID: "profile", Root: "/private/tmp/inspection-only", Device: 1, Inode: 9007199254740993}) {
			t.Fatal("crossed binding or missing deadline", q.Profile)
		}
		return &inspection.StateResult{}, nil
	}
	code := RunState(d, stateArgs(), &out, &diagnostic)
	var value map[string]any
	if code != 0 || calls != 1 || diagnostic.Len() != 0 || json.Unmarshal(out.Bytes(), &value) != nil || value["recoveryAuthorized"] != false || value["profileRoot"].(map[string]any)["inode"] != "9007199254740993" {
		t.Fatal("metadata lost identity/precision or invented authority", out.String())
	}
}

func TestStateFailureDisclosesNoRawErrorAndNeverRepeats(t *testing.T) {
	for _, kind := range []string{"error", "missing", "short-write"} {
		t.Run(kind, func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			sink := &writer{answer: func(p []byte) (int, error) { return out.Write(p) }}
			if kind == "short-write" {
				sink.answer = func(p []byte) (int, error) { return len(p) - 1, nil }
			}
			calls := 0
			d := dependencies()
			d.State = func(context.Context, inspection.StateQuery) (*inspection.StateResult, error) {
				calls++
				if kind == "error" {
					return nil, errors.New("private raw diagnostic must not be disclosed")
				}
				if kind == "missing" {
					return nil, nil
				}
				return &inspection.StateResult{}, nil
			}
			code := RunState(d, stateArgs(), sink, &diagnostic)
			if code != 1 || calls != 1 || out.Len() != 0 || strings.Contains(diagnostic.String(), "private") {
				t.Fatal("failed inspection repeated or disclosed raw data", code, calls)
			}
		})
	}
}

// stateLine is a fully populated observation and its exact line.
func stateLine(planCount int) (*inspection.StateResult, string) {
	value := &inspection.StateResult{
		Computer: recovery.RecoveryRoot{Path: "/private/computer", Device: 7, Inode: 8}, Chat: recovery.RecoveryRoot{Path: "/private/chat", Device: 2, Inode: 3},
		Lifecycle: repo.RecoveryLifecycleInspection{Scope: journal.Scope{ProfileID: "profile", BackendGeneration: "generation"}, SnapshotDigest: [32]byte{0xab}, Version: 3, WriteCount: 4, TurnCount: 5, PlanCount: planCount,
			Incarnations: make([]string, 6), Retirement: &repo.RecoveryLifecycleRetirement{}},
		Mutations: recovery.ComputerEmptyInspection{MutationsDevice: 9, MutationsInode: 10, LockDevice: 11, LockInode: 12},
	}
	plan := ""
	if planCount != 0 {
		plan = `"chatPlanCount":` + strconv.Itoa(planCount) + `,`
	}
	return value, `{"schema":"farol-native-state-inspection/1","inspectionBuildId":` + strconv.Quote(build) + `,"profileId":"profile","profileRoot":{"device":"1","inode":"9007199254740993"},"chatRoot":{"device":"2","inode":"3"},"observedChatGeneration":"generation","chatSnapshotSha256":"ab` + strings.Repeat("00", 31) + `","chatVersion":3,"chatWriteCount":4,"chatTurnCount":5,` + plan + `"chatIncarnationCount":6,"chatRetirementRecorded":true,"computerRoot":{"device":"7","inode":"8"},"emptyMutationRoot":{"device":"9","inode":"10"},"mutationLock":{"device":"11","inode":"12"},"recoveryAuthorized":false}` + "\n"
}

// inspect-native-state: the deadline is exactly 2 s from the call; the line is
// written once, whole, after the observation returned inside the deadline. A
// refused, missing or late observation exits 1 with
// NATIVE_STATE_INSPECTION_UNAVAILABLE and writes nothing; a short or failed
// write, or a whole one that returns at or after the deadline, exits 1 with
// NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED.
func TestStateOutputBoundaries(t *testing.T) {
	for _, kind := range []string{"exact", "exact-plan", "short", "vanished", "late-write", "deadline-write", "late-observation", "refused", "missing"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				plan := 0
				if kind == "exact-plan" {
					plan = 7
				}
				value, line := stateLine(plan)
				out := &writer{}
				switch kind {
				case "short":
					out.answer = func(p []byte) (int, error) { return len(p) - 1, nil }
				case "vanished":
					out.answer = func([]byte) (int, error) { return 0, io.ErrClosedPipe }
				case "late-write":
					out.answer = func(p []byte) (int, error) { time.Sleep(3 * time.Second); return len(p), nil }
				case "deadline-write":
					out.answer = func(p []byte) (int, error) { time.Sleep(2 * time.Second); return len(p), nil }
				}
				var diagnostics bytes.Buffer
				started := time.Now()
				calls := 0
				d := dependencies()
				d.State = func(ctx context.Context, _ inspection.StateQuery) (*inspection.StateResult, error) {
					calls++
					if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(started.Add(2*time.Second)) {
						t.Errorf("deadline %v, want %v", deadline, started.Add(2*time.Second))
					}
					switch kind {
					case "late-observation":
						time.Sleep(2*time.Second + time.Millisecond)
					case "refused":
						return nil, errors.New("refused")
					case "missing":
						return nil, nil
					}
					return value, nil
				}
				code := RunState(d, stateArgs(), out, &diagnostics)
				want := map[string]struct {
					code        int
					writes      int
					diagnostics string
				}{
					"exact": {0, 1, ""}, "exact-plan": {0, 1, ""},
					"late-write":       {1, 1, "NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"deadline-write":   {1, 1, "NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"short":            {1, 1, "NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"vanished":         {1, 1, "NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"late-observation": {1, 0, "NATIVE_STATE_INSPECTION_UNAVAILABLE\n"},
					"refused":          {1, 0, "NATIVE_STATE_INSPECTION_UNAVAILABLE\n"},
					"missing":          {1, 0, "NATIVE_STATE_INSPECTION_UNAVAILABLE\n"},
				}[kind]
				if code != want.code || calls != 1 || len(out.writes) != want.writes || diagnostics.String() != want.diagnostics {
					t.Fatalf("exit %d, calls %d, writes %d, diagnostics %q", code, calls, len(out.writes), diagnostics.String())
				}
				if want.writes == 1 && string(out.writes[0]) != line {
					t.Fatalf("line changed:\n got %q\nwant %q", out.writes[0], line)
				}
			})
		})
	}
}

// The clock reaches the deadline while the observation runs and the
// context's own timer has not fired: the observation is late, nothing is
// written, and the command exits 1 with NATIVE_STATE_INSPECTION_UNAVAILABLE.
func TestStateRefusesAnObservationPastTheDeadlineOnTheClock(t *testing.T) {
	value, _ := stateLine(0)
	started := time.Now()
	now := started
	d := dependencies()
	d.Now = func() time.Time { return now }
	d.State = func(ctx context.Context, _ inspection.StateQuery) (*inspection.StateResult, error) {
		now = started.Add(StateTimeout)
		if ctx.Err() != nil {
			t.Fatal("the context's timer fired; the clock is not what is tested")
		}
		return value, nil
	}
	out := &writer{}
	var diagnostics bytes.Buffer
	if code := RunState(d, stateArgs(), out, &diagnostics); code != 1 || len(out.writes) != 0 || diagnostics.String() != "NATIVE_STATE_INSPECTION_UNAVAILABLE\n" {
		t.Fatalf("exit %d, writes %d, diagnostics %q", code, len(out.writes), diagnostics.String())
	}
}

func TestNewStateNeverTouchesStandardInput(t *testing.T) {
	d := dependencies()
	d.State = func(context.Context, inspection.StateQuery) (*inspection.StateResult, error) {
		return nil, errors.New("refused")
	}
	command := NewState(d)
	var out, diagnostics bytes.Buffer
	if command.Name != StateName || command.Run(stateArgs(), untouched{t}, closer{&out}, &diagnostics) != 1 || diagnostics.String() != "NATIVE_STATE_INSPECTION_UNAVAILABLE\n" {
		t.Fatal(command.Name, diagnostics.String())
	}
}

// untouched fails the test if the command uses standard input.
type untouched struct{ t *testing.T }

func (u untouched) Read([]byte) (int, error) { u.t.Error("standard input read"); return 0, io.EOF }
func (u untouched) Close() error             { u.t.Error("standard input closed"); return nil }

type closer struct{ io.Writer }

func (closer) Close() error { return nil }
