package process

import (
	"bytes"
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestOwnedTerminalCancelUnknownAndLateCancellationRefuse(t *testing.T) {
	for _, fault := range []string{"cancel-pending", "cancel-unknown", "cancel-failure", "cancel-handle", "context-before", "context-last-page", "pending-start"} {
		t.Run(fault, func(t *testing.T) {
			f := newOwnedFixture(t, bytes.Repeat([]byte("x"), windowBytes+1), nil, true)
			completeOwned(t, f)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "cancel-pending":
				f.s.cancelAttempted = true
			case "cancel-unknown":
				f.s.cancelAttempted = true
				f.s.cancellation = &client.CancelReceipt{Handle: "owned-child", Status: processdomain.CancelStatusUnknown}
			case "cancel-failure":
				f.s.cancelAttempted, f.s.cancelFailure = true, fail("PROCESS_CANCEL_UNKNOWN", true)
			case "cancel-handle":
				f.s.cancelAttempted = true
				f.s.cancellation = &client.CancelReceipt{Handle: "other-child", Status: processdomain.CancelStatusRequested}
			case "context-before":
				cancel()
			case "context-last-page":
				f.child.mutate = func(page int, _ *processdomain.Observation) {
					if page == 2 {
						cancel()
					}
				}
			case "pending-start":
				f.s.pending = true
			}
			if out, err := f.s.captureOwnedTerminal(ctx, captureOwnedTerminalCommand{}); out != nil || err == nil || f.s.terminal || f.child.cancels != 0 {
				t.Fatal("pending/uncertain cancellation or late context escaped", err)
			}
			wantReads := 0
			if fault == "context-last-page" {
				wantReads = 2
			}
			if f.child.reads != wantReads {
				t.Fatal("fenced capture still read child")
			}
		})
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
				o, err := f.s.newConnectorObserver(current, workspace)
				if err != nil {
					t.Fatal(err)
				}
				first, err := o.Read(context.Background(), OutputCommand{Handle: f.child.Handle()})
				if err != nil || first == nil || first.Observation.StdoutNext != windowBytes {
					t.Fatal("missing first window", err)
				}
				f.child.mutate = func(_ int, _ *processdomain.Observation) {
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
				f.child.mutate = func(page int, out *processdomain.Observation) {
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
	if o, err := f.s.newConnectorObserver(nil, workspace); o != nil || err == nil {
		t.Fatal("missing authority accepted")
	}
	if o, err := f.s.newConnectorObserver(current, nil); o != nil || err == nil {
		t.Fatal("missing workspace accepted")
	}
	o, err := f.s.newConnectorObserver(current, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := o.Read(nil, OutputCommand{Handle: f.child.Handle()}); out != nil || err == nil || f.child.reads != 0 || workspace.calls != 0 || f.s.uncertain {
		t.Fatal("missing context permitted IO", err)
	}
}

// Controlled original-child observations, not native supervisor qualification.
func TestSupervisedResultPreservesRootFactsWithoutCleanupPromotion(t *testing.T) {
	f := newOwnedFixture(t, []byte("output"), []byte("diagnostic"), true)
	supervisor := processdomain.SupervisorRunning
	f.child.mutate = func(_ int, o *processdomain.Observation) {
		o.Supervisor = supervisor
		o.GroupCleanup, o.DescendantCleanup = processdomain.CleanupUnverified, processdomain.CleanupUnverified
	}
	read, err := f.s.Output(context.Background(), OutputCommand{Handle: f.child.handle})
	if err != nil || read.State != processdomain.Running || f.s.uncertain || f.s.terminal || read.Observation.Root != processdomain.RootExited || read.Observation.ExitCode == nil {
		t.Fatal("pending supervisor either claimed completion or poisoned original observation", read, err)
	}
	supervisor = processdomain.SupervisorExited
	completeOwned(t, f)
	// Internal retention requires neither renewal nor current READ disclosure.
	f.clock.now = f.clock.now.Add(time.Minute)
	f.lease.closed = true
	result, err := f.s.capture(context.Background())
	if err != nil || result.State() != processdomain.Exited || string(result.Observation.Stdout) != "output" ||
		result.Observation.Supervisor != processdomain.SupervisorExited || result.Observation.GroupCleanup != processdomain.CleanupUnverified ||
		result.Observation.DescendantCleanup != processdomain.CleanupUnverified || !f.s.terminal {
		t.Fatal("known root result lost or cleanup promoted", result, err)
	}
	if f.child.waits.Load() != 1 || f.launch.calls != 1 || f.r.calls != 1 || f.child.cancels != 0 {
		t.Fatal("retention changed original execution")
	}
	if out, err := f.s.Output(context.Background(), OutputCommand{Handle: f.child.handle}); out != nil || err == nil {
		t.Fatal("retention renewed disclosure")
	}
}

func TestSupervisedResultDoesNotClearUnknownOrIncompleteOwnership(t *testing.T) {
	for _, name := range []string{"legacy", "running", "unknown", "undrained", "running-root", "pending-cleanup", "prior-unknown", "cancel-unknown"} {
		t.Run(name, func(t *testing.T) {
			f := newOwnedFixture(t, []byte("output"), nil, true)
			f.child.mutate = func(_ int, o *processdomain.Observation) {
				o.Supervisor = processdomain.SupervisorExited
				o.GroupCleanup, o.DescendantCleanup = processdomain.CleanupUnverified, processdomain.CleanupUnverified
				switch name {
				case "legacy":
					o.Supervisor = ""
				case "running":
					o.Supervisor = processdomain.SupervisorRunning
				case "unknown":
					o.Supervisor = processdomain.SupervisorUnknown
				case "undrained":
					o.OutputDrained = false
				case "running-root":
					o.Root, o.Waited, o.ExitCode = processdomain.RootRunning, false, nil
				case "pending-cleanup":
					o.GroupCleanup = processdomain.CleanupPending
				}
			}
			if name == "prior-unknown" {
				f.s.uncertain = true
				if err := waitOwned(t, context.Background(), f.s); err == nil {
					t.Fatal("unknown operation regained completion ownership")
				}
			} else {
				completeOwned(t, f)
			}
			if name == "cancel-unknown" {
				f.s.cancelAttempted = true
				f.s.cancelFailure = fail("PROCESS_CANCEL_UNKNOWN", true)
			}
			refuseOwned(t, f.s)
			if f.s.terminal || f.launch.calls != 1 || f.r.calls != 1 {
				t.Fatal("unverified execution became settled or was reissued")
			}
		})
	}
}
