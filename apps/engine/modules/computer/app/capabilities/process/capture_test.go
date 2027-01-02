package process

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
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
				f.s.cancellation = &clientport.CancelReceipt{
					Handle: "owned-child",
					Status: process.CancelStatusUnknown,
				}
			case "cancel-failure":
				f.s.cancelAttempted, f.s.cancelFailure = true, fail("PROCESS_CANCEL_UNKNOWN", true)
			case "cancel-handle":
				f.s.cancelAttempted = true
				f.s.cancellation = &clientport.CancelReceipt{
					Handle: "other-child",
					Status: process.CancelStatusRequested,
				}
			case "context-before":
				cancel()
			case "context-last-page":
				f.child.mutate = func(page int, _ *process.Observation) {
					if page == 2 {
						cancel()
					}
				}
			case "pending-start":
				f.s.pending = true
			}
			if out, err := f.s.Capture(ctx); out != nil || err == nil || f.s.terminal || f.child.cancels != 0 {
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
			out, err := f.s.Capture(context.Background())
			if err != nil || out == nil || !out.Valid() || !bytes.Equal(out.Observation.Stdout, stdout) || !bytes.Equal(out.Observation.Stderr, stderr) || out.Intent != f.s.intent || out.Scope != f.s.connector {
				t.Fatal("complete original result missing", err)
			}
			current, read := connectorReadSelectionDouble(f.clock, f.lease.startedExecution)
			reader, err := newRetainedObserver(*out, current, workspaceFixture(f.s, read), f.clock)
			if err != nil {
				t.Fatal(err)
			}
			request := outputCommand{Handle: out.Observation.Handle}
			page, err := reader.page(context.Background(), request)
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
			if page, err := reader.page(context.Background(), request); page != nil || err == nil {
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
				current, read := connectorReadSelectionDouble(f.clock, f.lease.startedExecution)
				workspace := workspaceFixture(f.s, read)
				o, err := f.s.newConnectorObserver(current, workspace)
				if err != nil {
					t.Fatal(err)
				}
				first, err := o.Read(context.Background(), outputCommand{Handle: f.child.Handle()})
				if err != nil || first == nil || first.Observation.StdoutNext != windowBytes {
					t.Fatal("missing first window", err)
				}
				f.child.mutate = func(_ int, _ *process.Observation) {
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
				page, err := o.Read(context.Background(), outputCommand{
					Handle:       f.child.Handle(),
					StdoutOffset: first.Observation.StdoutNext,
				})
				if fault == "unknown-final" {
					if err != nil || page == nil || page.State != process.Unknown {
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
				f.child.mutate = func(page int, out *process.Observation) {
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
	current, read := connectorReadSelectionDouble(f.clock, f.lease.startedExecution)
	workspace := workspaceFixture(f.s, read)
	if o, err := f.s.newConnectorObserver(nil, workspace); o != nil || err == nil {
		t.Fatal("missing authority accepted")
	}
	if o, err := f.s.newConnectorObserver(current, nil); o != nil || err == nil {
		t.Fatal("missing workspace accepted")
	}
	if out, err := f.s.Read(nil, capabilityport.ProcessReadParams{
		Reader:    current,
		Workspace: workspace,
		Handle:    f.child.Handle(),
		Window:    process.Window{},
	}); out != nil || err == nil || f.child.reads != 0 || workspace.calls != 0 || f.s.uncertain {
		t.Fatal("missing context permitted IO", err)
	}
}

// Controlled original-child observations, not native supervisor qualification.
func TestSupervisedResultPreservesRootFactsWithoutCleanupPromotion(t *testing.T) {
	f := newOwnedFixture(t, []byte("output"), []byte("diagnostic"), true)
	supervisor := process.SupervisorRunning
	f.child.mutate = func(_ int, o *process.Observation) {
		o.Supervisor = supervisor
		o.GroupCleanup, o.DescendantCleanup = process.CleanupUnverified, process.CleanupUnverified
	}
	read, err := f.s.output(context.Background(), outputCommand{Handle: f.child.handle})
	if err != nil || read.State != process.Running || f.s.uncertain || f.s.terminal || read.Observation.Root != process.RootExited || read.Observation.ExitCode == nil {
		t.Fatal("pending supervisor either claimed completion or poisoned original observation", read, err)
	}
	supervisor = process.SupervisorExited
	completeOwned(t, f)
	// Internal retention requires neither renewal nor current READ disclosure.
	f.clock.now = f.clock.now.Add(time.Minute)
	f.lease.closed = true
	result, err := f.s.Capture(context.Background())
	if err != nil || result.State() != process.Exited || string(result.Observation.Stdout) != "output" ||
		result.Observation.Supervisor != process.SupervisorExited || result.Observation.GroupCleanup != process.CleanupUnverified ||
		result.Observation.DescendantCleanup != process.CleanupUnverified || !f.s.terminal {
		t.Fatal("known root result lost or cleanup promoted", result, err)
	}
	if f.child.waits.Load() != 1 || f.launch.calls != 1 || f.r.calls != 1 || f.child.cancels != 0 {
		t.Fatal("retention changed original execution")
	}
	if out, err := f.s.output(context.Background(), outputCommand{Handle: f.child.handle}); out != nil || err == nil {
		t.Fatal("retention renewed disclosure")
	}
}

func TestSupervisedResultDoesNotClearUnknownOrIncompleteOwnership(t *testing.T) {
	for _, name := range []string{"legacy", "running", "unknown", "undrained", "running-root", "pending-cleanup", "prior-unknown", "cancel-unknown"} {
		t.Run(name, func(t *testing.T) {
			f := newOwnedFixture(t, []byte("output"), nil, true)
			f.child.mutate = func(_ int, o *process.Observation) {
				o.Supervisor = process.SupervisorExited
				o.GroupCleanup, o.DescendantCleanup = process.CleanupUnverified, process.CleanupUnverified
				switch name {
				case "legacy":
					o.Supervisor = ""
				case "running":
					o.Supervisor = process.SupervisorRunning
				case "unknown":
					o.Supervisor = process.SupervisorUnknown
				case "undrained":
					o.OutputDrained = false
				case "running-root":
					o.Root, o.Waited, o.ExitCode = process.RootRunning, false, nil
				case "pending-cleanup":
					o.GroupCleanup = process.CleanupPending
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

func TestOwnedTerminalFullWindowsAfterExpiryOrConnectorClosure(t *testing.T) {
	for _, size := range []int{0, 7, windowBytes + 31, MaximumOutput} {
		for _, mode := range []string{"expired", "closed"} {
			t.Run(mode+"/"+strconv.Itoa(size), func(t *testing.T) {
				stdout := bytes.Repeat([]byte{0xff}, size*3/4)
				stderr := bytes.Repeat([]byte{0}, size-len(stdout))
				f := newOwnedFixture(t, stdout, stderr, true)
				intent, scope := f.s.intent, f.s.connector
				f.clock.now = f.lease.deadline
				f.lease.closed = mode == "closed"
				f.child.mutate = func(_ int, out *process.Observation) { out.TimedOut, out.AuthorityLost = true, true }
				accesses := f.lease.accesses
				completeOwned(t, f)
				out, err := f.s.Capture(context.Background())
				if err != nil || out == nil || !out.Valid() || !bytes.Equal(out.Observation.Stdout, stdout) ||
					!bytes.Equal(out.Observation.Stderr, stderr) || !out.Observation.TimedOut || !out.Observation.AuthorityLost ||
					!out.Intent.Same(intent) || out.Scope != scope || f.lease.accesses != accesses {
					t.Fatal("private retention lost complete original facts or consulted authority", err)
				}
				wantReads := max(1, (max(len(stdout), len(stderr))+windowBytes-1)/windowBytes)
				if f.child.reads != wantReads || f.child.waits.Load() != 1 || f.child.cancels != 0 || f.launch.calls != 1 || f.r.calls != 1 {
					t.Fatal("capture exceeded exact windows or made another effect")
				}
				if size > 0 {
					out.Observation.Stdout[0] = 1
					out.Observation.Stderr[0] = 1
					*out.Observation.ExitCode = 0
					if stdout[0] != 0xff || stderr[0] != 0 {
						t.Fatal("capture exposed the child's retained byte slices")
					}
				}
				if out, err := f.s.output(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil || f.child.reads != wantReads {
					t.Fatal("internal capture granted public execution READ", err)
				}
				current, read := connectorReadSelectionDouble(f.clock, f.lease.startedExecution)
				workspace := workspaceFixture(f.s, read)
				observer, err := f.s.newConnectorObserver(current, workspace)
				if err != nil {
					t.Fatal(err)
				}
				read.revoked = true
				if out, err := observer.Read(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil || workspace.calls != 0 || f.child.reads != wantReads {
					t.Fatal("retention bypassed the current connector READ guard", err)
				}
			})
		}
	}
}

func TestOwnedTerminalRequiresConnectorProvenanceAndKnownCompletion(t *testing.T) {
	f := newOwnedFixture(t, nil, nil, true)
	refuseOwned(t, f.s)
	if f.child.reads != 0 {
		t.Fatal("capture read before known completion")
	}
}

func TestOwnedTerminalFactDriftAndMalformedPagesStayUnknown(t *testing.T) {
	for _, fault := range []string{"exit", "aliased-exit", "signal", "root", "wait", "drain", "group", "descendants", "pending-cleanup", "size", "limit", "cancel", "timeout", "authority", "handle", "offset", "next", "oversize", "window", "zero-progress", "nil"} {
		t.Run(fault, func(t *testing.T) {
			f := newOwnedFixture(t, bytes.Repeat([]byte("x"), windowBytes+3), nil, true)
			sharedCode := 4
			f.child.mutate = func(page int, out *process.Observation) {
				if fault == "aliased-exit" {
					out.ExitCode = &sharedCode
				}
				if page != 2 {
					return
				}
				switch fault {
				case "exit":
					*out.ExitCode = 5
				case "aliased-exit":
					sharedCode = 5
				case "signal":
					out.ExitCode, out.ExitSignal = nil, 9
				case "root":
					out.Root = process.RootRunning
				case "wait":
					out.Waited = false
				case "drain":
					out.OutputDrained = false
				case "group":
					out.GroupCleanup = process.CleanupUnverified
				case "descendants":
					out.DescendantCleanup = process.CleanupUnverified
				case "pending-cleanup":
					out.GroupCleanup = process.CleanupPending
				case "size":
					out.StdoutBytes++
				case "limit":
					out.OutputLimitReached = true
				case "cancel":
					out.CancelRequested = true
				case "timeout":
					out.TimedOut = true
				case "authority":
					out.AuthorityLost = true
				case "handle":
					out.Handle = "other-child"
				case "offset":
					out.StdoutOffset++
				case "next":
					out.StdoutNext++
				case "oversize":
					out.StdoutBytes = MaximumOutput + 1
				case "window":
					out.Stdout = bytes.Repeat([]byte("x"), windowBytes+1)
				case "zero-progress":
					out.Stdout, out.StdoutNext = nil, out.StdoutOffset
				case "nil":
					out.ExitCode, out.ExitSignal = nil, 0
				}
			}
			completeOwned(t, f)
			unknown(t, refuseOwned(t, f.s))
			if !f.s.uncertain || f.s.terminal || f.child.reads != 2 {
				t.Fatal("drift did not fence retention")
			}
			f.child.mutate = nil
			unknown(t, refuseOwned(t, f.s))
			if f.child.reads != 2 || f.child.cancels != 0 || f.child.waits.Load() != 1 {
				t.Fatal("sticky unknown allowed another IO attempt")
			}
		})
	}
}

func TestOwnedTerminalOwnerDriftDuringWaitOrReadStaysUnknown(t *testing.T) {
	for _, phase := range []string{"wait", "first-page", "last-page"} {
		for _, fault := range []string{"child", "handle", "intent", "scope", "uncertain", "cancel-unknown"} {
			t.Run(phase+"/"+fault, func(t *testing.T) {
				f := newOwnedFixture(t, bytes.Repeat([]byte("x"), windowBytes+1), nil, true)
				mutate := func() {
					f.s.gate.Lock()
					defer f.s.gate.Unlock()
					switch fault {
					case "child":
						f.s.child = &ownedCompletionDouble{
							handle: "owned-child",
							gate:   f.child.gate,
						}
					case "handle":
						f.child.handle = "other-child"
					case "intent":
						f.s.intent.Binding.TurnID = "other-turn"
					case "scope":
						f.s.connector.Host.ProfileID = "other-profile"
					case "uncertain":
						f.s.uncertain = true
					case "cancel-unknown":
						f.s.cancelAttempted = true
						f.s.cancellation = &clientport.CancelReceipt{
							Handle: "owned-child",
							Status: process.CancelStatusUnknown,
						}
					}
				}
				if phase == "wait" {
					f.child.wait = func(context.Context) error { mutate(); return nil }
					if err := waitOwned(t, context.Background(), f.s); err == nil || f.s.completed {
						t.Fatal("owner drift during completion became known")
					}
				} else {
					completeOwned(t, f)
					f.child.mutate = func(page int, _ *process.Observation) {
						if phase == "first-page" && page == 1 || phase == "last-page" && page == 2 {
							mutate()
						}
					}
				}
				refuseOwned(t, f.s)
				if f.s.terminal || f.child.reads > 2 || f.child.waits.Load() != 1 || f.child.cancels != 0 {
					t.Fatal("late owner drift escaped retention fence")
				}
			})
		}
	}
}

func TestOwnedTerminalBoundsTinyWindows(t *testing.T) {
	f := newOwnedFixture(t, bytes.Repeat([]byte("x"), maximumTerminalPages+1), nil, true)
	f.child.pageBytes = 1
	completeOwned(t, f)
	if err := refuseOwned(t, f.s); err.Error() != "PROCESS_RESULT_WINDOW_LIMIT" || f.child.reads != maximumTerminalPages || f.s.terminal {
		t.Fatal("incomplete bounded capture escaped or looped without bound", err)
	}
}

func TestOwnedTerminalPreservesSignalAndCopiesExitFacts(t *testing.T) {
	f := newOwnedFixture(t, []byte("signal bytes"), nil, true)
	f.child.mutate = func(_ int, out *process.Observation) { out.ExitCode, out.ExitSignal = nil, 9 }
	completeOwned(t, f)
	out, err := f.s.Capture(context.Background())
	if err != nil || out == nil || out.Observation.ExitCode != nil || out.Observation.ExitSignal != 9 || !out.Valid() {
		t.Fatal("signal facts lost", err)
	}
}

func TestOwnedTerminalMissingOrRefusedObservationNeverProducesResult(t *testing.T) {
	for _, fault := range []string{"nil", "refused", "unknown", "raw-error", "undrained", "unknown-group", "unknown-descendants"} {
		t.Run(fault, func(t *testing.T) {
			f := newOwnedFixture(t, []byte("retained bytes"), nil, true)
			completeOwned(t, f)
			switch fault {
			case "nil":
				f.child.nilRead = true
			case "refused":
				f.child.readError = &domain.NativeFailure{}
			case "unknown":
				f.child.readError = &domain.NativeFailure{Unknown: true}
			case "raw-error":
				f.child.readError = errors.New("unknown read")
			case "undrained":
				f.child.mutate = func(_ int, out *process.Observation) { out.OutputDrained = false }
			case "unknown-group":
				f.child.mutate = func(_ int, out *process.Observation) { out.GroupCleanup = process.CleanupUnverified }
			case "unknown-descendants":
				f.child.mutate = func(_ int, out *process.Observation) { out.DescendantCleanup = process.CleanupUnverified }
			}
			err := refuseOwned(t, f.s)
			if fault == "refused" {
				if err.Error() != "PROCESS_NATIVE_REFUSED" {
					t.Fatal(err)
				}
			} else {
				unknown(t, err)
				unknown(t, refuseOwned(t, f.s))
			}
			if f.child.reads != 1 || f.s.terminal || f.child.cancels != 0 {
				t.Fatal("missing/unknown output escaped or caused another attempt")
			}
		})
	}
}

func TestOwnedTerminalMaximumSingleStreamAndImmutableExitCode(t *testing.T) {
	for _, stream := range []string{"stdout", "stderr"} {
		t.Run(stream, func(t *testing.T) {
			data := bytes.Repeat([]byte{0xff}, MaximumOutput)
			var stdout, stderr []byte
			if stream == "stdout" {
				stdout = data
			} else {
				stderr = data
			}
			f := newOwnedFixture(t, stdout, stderr, true)
			code := 4
			f.child.mutate = func(_ int, out *process.Observation) { out.ExitCode = &code }
			f.s.clock = forbiddenOwnedClock{}
			accesses := f.lease.accesses
			completeOwned(t, f)
			out, err := f.s.Capture(context.Background())
			if err != nil || out == nil || !bytes.Equal(out.Observation.Stdout, stdout) || !bytes.Equal(out.Observation.Stderr, stderr) ||
				f.child.reads != MaximumOutput/windowBytes || f.lease.accesses != accesses {
				t.Fatal("maximum stream was not collected in exact bounded windows", err)
			}
			code = 9
			if *out.Observation.ExitCode != 4 {
				t.Fatal("exit code remained aliased to child memory")
			}
		})
	}
}

type forbiddenOwnedClock struct{}

func (forbiddenOwnedClock) Now() time.Time { panic("internal retention consulted authority clock") }

func TestCapturePortReturnsTheOwnedResultOrNone(t *testing.T) {
	f := newOwnedFixture(t, []byte("port bytes"), nil, true)
	if out, err := f.s.Capture(context.Background()); out != nil || err == nil || err.Error() != "PROCESS_COMPLETION_UNAVAILABLE" {
		t.Fatal("refusal returned a result", out, err)
	}
	completeOwned(t, f)
	owned, err := f.s.Capture(context.Background())
	if err != nil || owned == nil {
		t.Fatal(err)
	}
	out, err := f.s.Capture(context.Background())
	if err != nil || out == nil || string(out.Observation.Stdout) != "port bytes" || !reflect.DeepEqual(*out, *owned) {
		t.Fatal("port lost the owned result", out, err)
	}
}
