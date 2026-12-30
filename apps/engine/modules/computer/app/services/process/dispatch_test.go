package process

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// These controlled owners exercise acknowledgement loss, not native execution,
// process cleanup, installed-app behavior or durable storage.
func TestStartedProcessDisclosureFailureIsUnknownAndRetainsOriginal(t *testing.T) {
	for _, phase := range []string{"initial-response", "retained-response"} {
		for _, fault := range []string{"withdrawn", "cancelled", "expired", "owner-unavailable"} {
			t.Run(phase+"/"+fault, func(t *testing.T) {
				f := newOwnedFixture(t, []byte("retained output"), nil, false)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				withdraw := func() {
					switch fault {
					case "withdrawn":
						f.lease.closed = true
					case "cancelled":
						cancel()
					case "expired":
						f.clock.now = f.lease.execution.deadline
					case "owner-unavailable":
						f.lease.rawError = errors.New("private owner unavailable")
					}
				}
				if phase == "initial-response" {
					f.launch.after = withdraw
				} else {
					start(t, f.s)
					withdraw()
				}
				for attempt := 0; attempt < 2; attempt++ {
					out, err := f.s.Dispatch(ctx, DispatchCommand{"operation"})
					unknown(t, err)
					if out != nil || err.Error() != "PROCESS_OUTCOME_UNKNOWN" || f.launch.calls != 1 || f.r.calls != 1 ||
						!f.s.started || f.s.child != f.child || f.s.handle != f.child.handle || f.s.uncertain {
						t.Fatal("lost acknowledgement changed the original execution owner", out, err)
					}
				}
				accesses := f.lease.accesses
				completeOwned(t, f)
				result, err := f.s.capture(context.Background())
				if err != nil || result == nil || string(result.Observation.Stdout) != "retained output" ||
					f.lease.accesses != accesses || f.child.waits.Load() != 1 || f.launch.calls != 1 || f.r.calls != 1 {
					t.Fatal("acknowledgement loss blocked retention or repeated execution", err)
				}
			})
		}
	}
}

func TestProcessDisclosureRefusalBeforeDispatchStaysRefused(t *testing.T) {
	for _, fault := range []string{"withdrawn", "cancelled", "expired", "owner-unavailable"} {
		t.Run(fault, func(t *testing.T) {
			f := newOwnedFixture(t, nil, nil, false)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "withdrawn":
				f.lease.closed = true
			case "cancelled":
				cancel()
			case "expired":
				f.clock.now = f.lease.execution.deadline
			case "owner-unavailable":
				f.lease.rawError = errors.New("private owner unavailable")
			}
			out, err := f.s.Dispatch(ctx, DispatchCommand{"operation"})
			var failure *processdomain.Failure
			if out != nil || err == nil || errors.As(err, &failure) && failure.Unknown || f.launch.calls != 0 || f.r.calls != 0 || f.s.started {
				t.Fatal("pre-dispatch refusal became an unknown execution", out, err)
			}
		})
	}
}

func TestOneAttemptAndImmutableDeadline(t *testing.T) {
	s, _, e, r, p := setup(t)
	original := e.deadline
	e.deadline = e.deadline.Add(time.Hour)
	start(t, s)
	start(t, s)
	if p.calls != 1 || r.calls != 1 || !p.deadline.Equal(original) {
		t.Fatalf("replayed/reset deadline: %d %d %v", p.calls, r.calls, p.deadline)
	}
	if _, err := s.Dispatch(context.Background(), DispatchCommand{"other"}); err == nil {
		t.Fatal("crossed operation")
	}
	if p.calls != 1 {
		t.Fatal("crossed operation executed")
	}
}

func TestPublicationUnknownExistingAndLostSpawnACKNeverReplay(t *testing.T) {
	for _, mode := range []string{"existing", "publication-error", "crossed-receipt", "spawn-unknown", "spawn-refused", "filesystem-refused", "filesystem-unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _, r, p := setup(t)
			switch mode {
			case "existing":
				r.status = repo.Existing
			case "publication-error":
				r.err = errors.New("publish ACK lost")
			case "crossed-receipt":
				r.corrupt = true
			case "spawn-unknown":
				p.err = &processdomain.NativeFailure{Unknown: true}
			case "spawn-refused":
				p.err = &processdomain.NativeFailure{Reason: processdomain.RefusalHelperPreflight}
			case "filesystem-refused":
				p.err = &processdomain.NativeFailure{FilesystemUnsupported: true}
			case "filesystem-unknown":
				p.err = &processdomain.NativeFailure{Unknown: true, FilesystemUnsupported: true}
			}
			_, first := s.Dispatch(context.Background(), DispatchCommand{"operation"})
			if first == nil {
				t.Fatal("accepted")
			}
			if mode != "spawn-refused" && mode != "filesystem-refused" {
				unknown(t, first)
			}
			if mode == "spawn-refused" {
				failure := failureOf(t, first)
				if failure.Unknown || failure.Code != "PROCESS_NATIVE_REFUSED" || failure.NativeRefusalReason != processdomain.RefusalHelperPreflight || s.child != nil || p.calls != 1 {
					t.Fatal("known helper failure lost its classification or retained a child")
				}
			}
			if mode == "filesystem-refused" && first.Error() != "PROCESS_FILESYSTEM_UNSUPPORTED" {
				t.Fatal("filesystem refusal lost", first)
			}
			_, second := s.Dispatch(context.Background(), DispatchCommand{"operation"})
			if second != first {
				t.Fatal("forgot irreversible outcome")
			}
			if r.calls != 1 || p.calls > 1 {
				t.Fatal("replayed")
			}
		})
	}
}

func TestRestartObservesExistingReservationOnly(t *testing.T) {
	s, c, e, r, p := setup(t)
	start(t, s)
	r.status = repo.Existing
	restarted, err := New("operation", e, p, r, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	_, err = restarted.Dispatch(context.Background(), DispatchCommand{"operation"})
	unknown(t, err)
	if p.calls != 1 {
		t.Fatal("restart redispatched")
	}
}

func TestCancellationOvertakesLaunchDuringReservation(t *testing.T) {
	s, _, _, journal, launch := setup(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	journal.before = cancel
	out, err := s.Dispatch(ctx, DispatchCommand{"operation"})
	if out != nil || failureOf(t, err).Code != "PROCESS_CANCELLED" || journal.calls != 1 || launch.calls != 0 {
		t.Fatal("cancelled reservation reached launch", err)
	}
	if out, again := s.Dispatch(t.Context(), DispatchCommand{"operation"}); out != nil || again != err || journal.calls != 1 || launch.calls != 0 {
		t.Fatal("a fresh context repeated the reserved operation")
	}
}
