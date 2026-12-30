package process

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type storedDouble struct {
	journalDouble
	result *TerminalResult
	err    error
	loads  []mutation.Identity
}

func (s *storedDouble) LoadProcessTerminal(_ context.Context, id mutation.Identity) (*TerminalResult, error) {
	s.loads = append(s.loads, id)
	return s.result, s.err
}

type observedFake struct {
	client.ObservationWorkspace
	original client.ObservedWorkspace
}

func TestObserverOpensOverTheSealsWorkspace(t *testing.T) {
	refusal := errors.New("unobservable")
	observe := ObserveOver(func(original client.ObservedWorkspace) (*observedFake, error) {
		return &observedFake{original: original}, refusal
	})
	out, err := observe(Seal{WorkspaceID: "work", Root: "/work", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}})
	got := out.(*observedFake).original
	if err != refusal || got.WorkspaceID != "work" || got.Root != "/work" || got.RootIdentity != (authority.RootIdentity{Device: "1", Inode: "2"}) {
		t.Fatal(got, err)
	}
}

// Exercise disclosure separately from the lifecycle owner's bounded collection.
func TestCaptureTerminalRetainsCompleteBoundedOutputAfterExecutionExpiry(t *testing.T) {
	for _, size := range []int{0, 7, windowBytes + 31, MaximumOutput} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			stdout, stderr := bytes.Repeat([]byte{0xff}, size/2), bytes.Repeat([]byte{0}, size-size/2)
			f := newOwnedFixture(t, stdout, stderr, true)
			f.clock.now = f.lease.deadline.Add(time.Millisecond)
			completeOwned(t, f)
			out, err := f.s.capture(context.Background())
			if err != nil || out == nil || !out.Valid() || !bytes.Equal(out.Observation.Stdout, stdout) || !bytes.Equal(out.Observation.Stderr, stderr) || out.Intent != f.s.intent || out.Scope != *f.s.connector {
				t.Fatal("complete original result missing", err)
			}
			current, read := connectorReadSelectionDouble(f.clock, f.lease.execution)
			reader, err := newRetainedObserver(*out, current, workspaceFixture(f.s, read), f.clock)
			if err != nil {
				t.Fatal(err)
			}
			request := OutputCommand{Handle: out.Observation.Handle}
			page, err := reader.Read(context.Background(), request)
			if err != nil || page == nil || !bytes.Equal(page.Observation.Stdout, stdout[:min(len(stdout), windowBytes)]) || !bytes.Equal(page.Observation.Stderr, stderr[:min(len(stderr), windowBytes)]) {
				t.Fatal("first retained window changed", err)
			}
			if size > 1 {
				page.Observation.Stdout[0] = 1
				if out.Observation.Stdout[0] != 0xff || stdout[0] != 0xff {
					t.Fatal("disclosure shared mutable output")
				}
			}
			f.clock.now = read.deadline
			if page, err := reader.Read(context.Background(), request); page != nil || err == nil {
				t.Fatal("retained read renewed expired authority")
			}
			if f.launch.calls != 1 || f.r.calls != 1 || f.child.cancels != 0 || f.child.reads > maximumTerminalPages {
				t.Fatal("retention renewed or executed")
			}
		})
	}
}

func TestCaptureTerminalRefusesPartialChangedAndLateDeniedResult(t *testing.T) {
	for _, fault := range []string{"running", "unknown", "zero-progress", "changed-exit", "changed-size", "changed-flags", "withdraw-page", "expire-page", "physical-final", "unknown-final"} {
		t.Run(fault, func(t *testing.T) {
			f := newOwnedFixture(t, bytes.Repeat([]byte("x"), windowBytes+3), nil, true)
			completeOwned(t, f)
			switch fault {
			case "running":
				f.child.running = true
			case "unknown":
				f.s.uncertain = true
			case "withdraw-page", "expire-page", "physical-final", "unknown-final":
				current, read := connectorReadSelectionDouble(f.clock, f.lease.execution)
				workspace := workspaceFixture(f.s, read)
				o, err := NewConnectorObserver(f.s, current, workspace)
				if err != nil {
					t.Fatal(err)
				}
				first, err := o.Read(context.Background(), OutputCommand{Handle: f.child.Handle()})
				if err != nil || first == nil || first.Observation.StdoutNext != windowBytes {
					t.Fatal("missing first window", err)
				}
				f.child.mutate = func(_ int, _ *Observation) {
					switch fault {
					case "withdraw-page":
						read.revoked = true
					case "expire-page":
						f.clock.now = read.deadline
					case "physical-final":
						workspace.value.RootIdentity.Inode = "changed"
					case "unknown-final":
						f.s.gate.Lock()
						f.s.uncertain = true
						f.s.gate.Unlock()
					}
				}
				page, err := o.Read(context.Background(), OutputCommand{Handle: f.child.Handle(), StdoutOffset: first.Observation.StdoutNext})
				if fault == "unknown-final" {
					if err != nil || page == nil || page.State != processdomain.Unknown {
						t.Fatal("uncertainty was cleared", err)
					}
				} else if page != nil || err == nil {
					t.Fatal("late denial disclosed a second window", err)
				}
				if f.child.reads != 2 || f.child.cancels != 0 || f.launch.calls != 1 || f.r.calls != 1 {
					t.Fatal("second window repeated an effect")
				}
				return
			default:
				f.child.mutate = func(page int, out *Observation) {
					if page != 2 {
						return
					}
					switch fault {
					case "zero-progress":
						out.Stdout, out.StdoutNext = nil, out.StdoutOffset
					case "changed-exit":
						*out.ExitCode = 9
					case "changed-size":
						out.StdoutBytes++
					case "changed-flags":
						out.TimedOut = true
					}
				}
			}
			refuseOwned(t, f.s)
			if f.launch.calls != 1 || f.r.calls != 1 || f.child.cancels != 0 || f.child.reads > 2 {
				t.Fatal("refusal repeated an effect")
			}
			if fault != "running" && fault != "unknown" {
				f.child.mutate = nil
				refuseOwned(t, f.s)
				if !f.s.uncertain || f.child.reads != 2 {
					t.Fatal("incoherent terminal result lost sticky uncertainty")
				}
			}
		})
	}
}

func TestCaptureTerminalBoundsValidTinyWindowsWithoutRenewal(t *testing.T) {
	f := newOwnedFixture(t, bytes.Repeat([]byte("x"), maximumTerminalPages+1), nil, true)
	f.child.pageBytes = 1
	completeOwned(t, f)
	if err := refuseOwned(t, f.s); err.Error() != "PROCESS_RESULT_WINDOW_LIMIT" || f.child.reads != maximumTerminalPages || f.launch.calls != 1 || f.child.cancels != 0 {
		t.Fatal("tiny windows exceeded bounded work", err, f.child.reads)
	}
}

func TestCaptureTerminalRefusesAnAbsentWitness(t *testing.T) {
	f := newOwnedFixture(t, []byte("x"), nil, true)
	current, read := connectorReadSelectionDouble(f.clock, f.lease.execution)
	workspace := workspaceFixture(f.s, read)
	if o, err := NewConnectorObserver(f.s, nil, workspace); o != nil || err == nil {
		t.Fatal("missing authority accepted")
	}
	if o, err := NewConnectorObserver(f.s, current, nil); o != nil || err == nil {
		t.Fatal("missing workspace accepted")
	}
	o, err := NewConnectorObserver(f.s, current, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := o.Read(nil, OutputCommand{Handle: f.child.Handle()}); out != nil || err == nil || f.child.reads != 0 || workspace.calls != 0 || f.s.uncertain {
		t.Fatal("missing context permitted IO", err)
	}
}
