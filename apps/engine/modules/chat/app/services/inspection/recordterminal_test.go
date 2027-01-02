package inspection

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func observation() recovery.TerminalObservation {
	return recovery.TerminalObservation{
		HandoffID:         "handoff",
		ReceiptDigest:     strings.Repeat("ab", 32),
		AckDigest:         strings.Repeat("cd", 32),
		BackendGeneration: "generation",
		HostLifetimeID:    "host",
		ChildLaunchID:     "child",
		ExitCode:          "0",
	}
}

// record runs Record with a reply that the harness logs as "ack".
func (h *harness) recordTerminal(ctx context.Context, in recovery.TerminalObservation, reply func(recovery.Acknowledgement) error) error {
	acknowledge := func(a recovery.Acknowledgement) error {
		if err := h.record("ack"); err != nil {
			return err
		}
		return reply(a)
	}
	if reply == nil {
		acknowledge = nil
	}
	result, err := For(h.service(), acknowledge).RecordTerminal(ctx, RecordTerminalCommand{
		Profile:     profile,
		Observation: in,
	})
	if (result == nil) == (err == nil) {
		panic("Record returned both or neither")
	}
	return err
}

func TestRecordObservesTheTerminalThenRepliesWhileTheStoreIsOpen(t *testing.T) {
	h := &harness{}
	var reply recovery.Acknowledgement
	err := h.recordTerminal(context.Background(), observation(), func(a recovery.Acknowledgement) error { reply = a; return nil })
	if err != nil {
		t.Fatal(err)
	}
	requireEvents(t, h, "qualify", "store", "recorder", "observe", "ack", "finalize", "store close", "profile close")
	in := observation()
	if reply != (recovery.Acknowledgement{
		HandoffID:     in.HandoffID,
		ReceiptDigest: in.ReceiptDigest,
		AckDigest:     in.AckDigest,
	}) {
		t.Fatalf("reply %+v", reply)
	}
	got := h.terminals[0]
	binding := handoff.Binding{
		ProfileID:         "profile",
		BackendGeneration: "generation",
		BuildID:           "build",
		HostLifetimeID:    "host",
		ChildLaunchID:     "child",
		ParentRoot: journal.Root{
			Device:   11,
			Inode:    12,
			OwnerUID: 20,
		},
		ChatRoot: journal.Root{
			Device:   11,
			Inode:    13,
			OwnerUID: 20,
		},
	}
	var receipt, ack [32]byte
	for i := range receipt {
		receipt[i], ack[i] = 0xab, 0xcd
	}
	if got.Publication != (handoff.Publication{
		Binding:       binding,
		HandoffID:     "handoff",
		ReceiptDigest: receipt,
	}) || got.KnownACKDigest != ack || got.Kind != handoff.NormalExit || got.StopMode != handoff.GracefulStop || got.ExitCode == nil || *got.ExitCode != 0 || got.Signal != "" {
		t.Fatalf("terminal %+v", got)
	}
}

func TestRecordKeepsTheObservedStopFacts(t *testing.T) {
	h := &harness{}
	in := observation()
	in.Forced, in.ExitCode, in.Signal = true, "", "SIGKILL"
	if err := h.recordTerminal(context.Background(), in, func(recovery.Acknowledgement) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := h.terminals[0]; got.StopMode != handoff.ForcedStop || got.ExitCode != nil || got.Signal != "SIGKILL" {
		t.Fatalf("terminal %+v", got)
	}
}

// The digests and the exit code are judged after the store opened; a
// malformed one is Invalid, observes nothing, replies nothing and is not
// fenced.
func TestRecordJudgesTheObservationAfterTheStoreOpened(t *testing.T) {
	for name, change := range map[string]func(*recovery.TerminalObservation){
		"receipt-zero": func(o *recovery.TerminalObservation) { o.ReceiptDigest = strings.Repeat("0", 64) },
		"receipt-case": func(o *recovery.TerminalObservation) { o.ReceiptDigest = strings.ToUpper(o.ReceiptDigest) },
		"ack-short":    func(o *recovery.TerminalObservation) { o.AckDigest = o.AckDigest[:62] },
		"exit-zero":    func(o *recovery.TerminalObservation) { o.ExitCode = "00" },
		"exit-range":   func(o *recovery.TerminalObservation) { o.ExitCode = "2147483648" },
	} {
		t.Run(name, func(t *testing.T) {
			h := &harness{}
			in := observation()
			change(&in)
			if err := h.recordTerminal(context.Background(), in, func(recovery.Acknowledgement) error { return nil }); !errors.Is(err, domain.ErrHandoffInvalid) {
				t.Fatal(err)
			}
			requireEvents(t, h, "qualify", "store", "recorder", "store close", "profile close")
		})
	}
}

func TestRecordFencesAFailedLateOrMissingReply(t *testing.T) {
	lost := errors.New("lost reply")
	for _, c := range []struct {
		name  string
		reply func(context.CancelFunc) func(recovery.Acknowledgement) error
		want  []error
	}{
		{"failed", func(context.CancelFunc) func(recovery.Acknowledgement) error {
			return func(recovery.Acknowledgement) error { return lost }
		}, []error{domain.ErrHandoffUnknown, lost}},
		{"late", func(cancel context.CancelFunc) func(recovery.Acknowledgement) error {
			return func(recovery.Acknowledgement) error { cancel(); return nil }
		}, []error{domain.ErrHandoffUnknown, context.Canceled}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := &harness{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := h.recordTerminal(ctx, observation(), c.reply(cancel))
			for _, want := range c.want {
				if !errors.Is(err, want) {
					t.Fatalf("%v does not join %v", err, want)
				}
			}
			requireEvents(t, h, "qualify", "store", "recorder", "observe", "ack", "fence", "store close", "profile close")
		})
	}
	h := &harness{}
	err := h.recordTerminal(context.Background(), observation(), nil)
	if !errors.Is(err, domain.ErrHandoffUnknown) || !errors.Is(err, domain.ErrHandoffInvalid) {
		t.Fatal(err)
	}
	requireEvents(t, h, "qualify", "store", "recorder", "observe", "fence", "store close", "profile close")
}

// pending is a context whose deadline has passed on the service's clock while
// its own timer has not fired yet: Done never closes and Err stays nil.
type pending struct {
	context.Context
	deadline time.Time
}

func (p pending) Deadline() (time.Time, bool) { return p.deadline, true }

// A reply that ends at or after the absolute deadline is unknown and fenced,
// even while the context's timer has not fired; the clock is read only after
// the reply returned. A reply that ends before the deadline is not fenced.
func TestRecordFencesAReplyThatEndsPastTheDeadline(t *testing.T) {
	deadline := time.Unix(1_000_000, 0)
	for _, c := range []struct {
		name string
		now  time.Time
		late bool
	}{
		{"at-deadline", deadline, true},
		{"after-deadline", deadline.Add(time.Millisecond), true},
		{"on-time", deadline.Add(-time.Nanosecond), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := &harness{}
			reads := 0
			h.now = func() time.Time {
				reads++
				if !slices.Contains(h.events, "ack") {
					t.Error("the clock was read before the reply")
				}
				return c.now
			}
			err := h.recordTerminal(pending{context.Background(), deadline}, observation(), func(recovery.Acknowledgement) error { return nil })
			if c.late {
				if !errors.Is(err, domain.ErrHandoffUnknown) {
					t.Fatalf("late reply returned %v", err)
				}
				requireEvents(t, h, "qualify", "store", "recorder", "observe", "ack", "fence", "store close", "profile close")
			} else {
				if err != nil {
					t.Fatal(err)
				}
				requireEvents(t, h, "qualify", "store", "recorder", "observe", "ack", "finalize", "store close", "profile close")
			}
			if reads == 0 {
				t.Error("the deadline was not judged on the service's clock")
			}
		})
	}
}

// A service without a clock cannot judge its reply's deadline: the record is
// refused before any effect and nothing is fenced.
func TestRecordWithoutAClockRefusesBeforeAnyEffect(t *testing.T) {
	h := &harness{}
	service := h.service()
	service.deps.Now = nil
	result, err := For(service, func(recovery.Acknowledgement) error { t.Fatal("replied"); return nil }).RecordTerminal(context.Background(), RecordTerminalCommand{
		Profile:     profile,
		Observation: observation(),
	})
	if result != nil || !errors.Is(err, domain.ErrHandoffInvalid) {
		t.Fatal(result, err)
	}
	requireEvents(t, h)
}

// A refusal before or at the observation returns its error with no reply and
// no fence; each opened owner still closes, the store before the profile.
func TestRecordReturnsEachRefusalUnfenced(t *testing.T) {
	failure := errors.New("failure")
	for _, c := range []struct {
		fail   string
		events []string
	}{
		{"qualify", []string{"qualify"}},
		{"roots", []string{"qualify", "profile close"}},
		{"store", []string{"qualify", "store", "profile close"}},
		{"recorder", []string{"qualify", "store", "recorder", "store close", "profile close"}},
		{"observe", []string{"qualify", "store", "recorder", "observe", "store close", "profile close"}},
	} {
		t.Run(c.fail, func(t *testing.T) {
			h := &harness{fail: map[string]error{c.fail: failure}}
			if err := h.recordTerminal(context.Background(), observation(), func(recovery.Acknowledgement) error { t.Fatal("refusal replied"); return nil }); !errors.Is(err, failure) {
				t.Fatal(err)
			}
			requireEvents(t, h, c.events...)
		})
	}
	closeErr := errors.New("close")
	h := &harness{fail: map[string]error{
		"store close":   closeErr,
		"profile close": closeErr,
	}}
	if err := h.recordTerminal(context.Background(), observation(), func(recovery.Acknowledgement) error { return nil }); !errors.Is(err, closeErr) {
		t.Fatal("close error lost", err)
	}
}

// Only a confirmation that arrived in time completes the step, after the
// reply. A failed completion is unknown; it is not retried and the step is not
// abandoned as well, since the failure has already fenced the store.
func TestRecordCompletesOnlyAConfirmedReply(t *testing.T) {
	failure := errors.New("not completed")
	h := &harness{fail: map[string]error{"finalize": failure}}
	err := h.recordTerminal(context.Background(), observation(), func(recovery.Acknowledgement) error { return nil })
	if !errors.Is(err, domain.ErrHandoffUnknown) || !errors.Is(err, failure) {
		t.Fatal("a failed completion was not unknown", err)
	}
	requireEvents(t, h, "qualify", "store", "recorder", "observe", "ack", "finalize", "store close", "profile close")
}
