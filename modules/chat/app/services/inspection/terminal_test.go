package inspection

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

func observation() port.TerminalObservation {
	return port.TerminalObservation{HandoffID: "handoff", ReceiptDigest: strings.Repeat("ab", 32), AckDigest: strings.Repeat("cd", 32), BackendGeneration: "generation", HostLifetimeID: "host", ChildLaunchID: "child", ExitCode: "0"}
}

// record runs Record with a reply that the harness logs as "ack".
func (h *harness) recordTerminal(ctx context.Context, in port.TerminalObservation, reply func(port.RecoveryAcknowledgement) error) error {
	acknowledge := func(a port.RecoveryAcknowledgement) error {
		if err := h.record("ack"); err != nil {
			return err
		}
		return reply(a)
	}
	if reply == nil {
		acknowledge = nil
	}
	result, err := h.service().Record(ctx, RecordCommand{Profile: profile, Observation: in, Acknowledge: acknowledge})
	if (result == nil) == (err == nil) {
		panic("Record returned both or neither")
	}
	return err
}

func TestRecordObservesTheTerminalThenRepliesWhileTheStoreIsOpen(t *testing.T) {
	h := &harness{}
	var reply port.RecoveryAcknowledgement
	err := h.recordTerminal(context.Background(), observation(), func(a port.RecoveryAcknowledgement) error { reply = a; return nil })
	if err != nil {
		t.Fatal(err)
	}
	requireEvents(t, h, "qualify", "store", "recorder", "observe", "ack", "deliver", "store close", "profile close")
	if len(h.delivered) != 1 || h.delivered[0] != terminalHead {
		t.Fatal("the recorded head was not delivered", h.delivered)
	}
	in := observation()
	if reply != (port.RecoveryAcknowledgement{HandoffID: in.HandoffID, ReceiptDigest: in.ReceiptDigest, AckDigest: in.AckDigest}) {
		t.Fatalf("reply %+v", reply)
	}
	got := h.terminals[0]
	binding := port.HandoffBinding{ProfileID: "profile", BackendGeneration: "generation", BuildID: "build", HostLifetimeID: "host", ChildLaunchID: "child",
		ParentRoot: port.JournalRoot{Device: 11, Inode: 12, OwnerUID: 20}, ChatRoot: port.JournalRoot{Device: 11, Inode: 13, OwnerUID: 20}}
	var receipt, ack [32]byte
	for i := range receipt {
		receipt[i], ack[i] = 0xab, 0xcd
	}
	if got.Publication != (port.HandoffPublication{Binding: binding, HandoffID: "handoff", ReceiptDigest: receipt}) || got.KnownACKDigest != ack || got.Kind != port.HandoffNormalExit || got.StopMode != port.HandoffGracefulStop || got.ExitCode == nil || *got.ExitCode != 0 || got.Signal != "" {
		t.Fatalf("terminal %+v", got)
	}
}

func TestRecordKeepsTheObservedStopFacts(t *testing.T) {
	h := &harness{}
	in := observation()
	in.Forced, in.ExitCode, in.Signal = true, "", "SIGKILL"
	if err := h.recordTerminal(context.Background(), in, func(port.RecoveryAcknowledgement) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := h.terminals[0]; got.StopMode != port.HandoffForcedStop || got.ExitCode != nil || got.Signal != "SIGKILL" {
		t.Fatalf("terminal %+v", got)
	}
}

// The digests and the exit code are judged after the store opened; a
// malformed one is Invalid, observes nothing, replies nothing and is not
// fenced.
func TestRecordJudgesTheObservationAfterTheStoreOpened(t *testing.T) {
	for name, change := range map[string]func(*port.TerminalObservation){
		"receipt-zero": func(o *port.TerminalObservation) { o.ReceiptDigest = strings.Repeat("0", 64) },
		"receipt-case": func(o *port.TerminalObservation) { o.ReceiptDigest = strings.ToUpper(o.ReceiptDigest) },
		"ack-short":    func(o *port.TerminalObservation) { o.AckDigest = o.AckDigest[:62] },
		"exit-zero":    func(o *port.TerminalObservation) { o.ExitCode = "00" },
		"exit-range":   func(o *port.TerminalObservation) { o.ExitCode = "2147483648" },
	} {
		t.Run(name, func(t *testing.T) {
			h := &harness{}
			in := observation()
			change(&in)
			if err := h.recordTerminal(context.Background(), in, func(port.RecoveryAcknowledgement) error { return nil }); !errors.Is(err, handoff.Invalid) {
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
		reply func(context.CancelFunc) func(port.RecoveryAcknowledgement) error
		want  []error
	}{
		{"failed", func(context.CancelFunc) func(port.RecoveryAcknowledgement) error {
			return func(port.RecoveryAcknowledgement) error { return lost }
		}, []error{handoff.Unknown, lost}},
		{"late", func(cancel context.CancelFunc) func(port.RecoveryAcknowledgement) error {
			return func(port.RecoveryAcknowledgement) error { cancel(); return nil }
		}, []error{handoff.Unknown, context.Canceled}},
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
	if !errors.Is(err, handoff.Unknown) || !errors.Is(err, handoff.Invalid) {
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
			err := h.recordTerminal(pending{context.Background(), deadline}, observation(), func(port.RecoveryAcknowledgement) error { return nil })
			if c.late {
				if !errors.Is(err, handoff.Unknown) {
					t.Fatalf("late reply returned %v", err)
				}
				requireEvents(t, h, "qualify", "store", "recorder", "observe", "ack", "fence", "store close", "profile close")
			} else {
				if err != nil {
					t.Fatal(err)
				}
				requireEvents(t, h, "qualify", "store", "recorder", "observe", "ack", "deliver", "store close", "profile close")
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
	result, err := service.Record(context.Background(), RecordCommand{Profile: profile, Observation: observation(), Acknowledge: func(port.RecoveryAcknowledgement) error { t.Fatal("replied"); return nil }})
	if result != nil || !errors.Is(err, handoff.Invalid) {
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
			if err := h.recordTerminal(context.Background(), observation(), func(port.RecoveryAcknowledgement) error { t.Fatal("refusal replied"); return nil }); !errors.Is(err, failure) {
				t.Fatal(err)
			}
			requireEvents(t, h, c.events...)
		})
	}
	closeErr := errors.New("close")
	h := &harness{fail: map[string]error{"store close": closeErr, "profile close": closeErr}}
	if err := h.recordTerminal(context.Background(), observation(), func(port.RecoveryAcknowledgement) error { return nil }); !errors.Is(err, closeErr) {
		t.Fatal("close error lost", err)
	}
}

// Only a reply delivered in time is delivered to the store, after the reply
// and for the head the recorder published. A failed delivery leaves the
// barrier, and so the outcome, unknown: the store is fenced as well.
func TestRecordDeliversOnlyAnOnTimeReply(t *testing.T) {
	cleared := errors.New("barrier not cleared")
	h := &harness{fail: map[string]error{"deliver": cleared}}
	err := h.recordTerminal(context.Background(), observation(), func(port.RecoveryAcknowledgement) error { return nil })
	if !errors.Is(err, handoff.Unknown) || !errors.Is(err, cleared) {
		t.Fatal("a failed delivery was not unknown", err)
	}
	requireEvents(t, h, "qualify", "store", "recorder", "observe", "ack", "deliver", "fence", "store close", "profile close")
	if len(h.delivered) != 1 || h.delivered[0] != terminalHead {
		t.Fatal("another head was delivered", h.delivered)
	}
	for name, reply := range map[string]func(port.RecoveryAcknowledgement) error{
		"failed":  func(port.RecoveryAcknowledgement) error { return errors.New("lost") },
		"missing": nil,
	} {
		h := &harness{}
		if err := h.recordTerminal(context.Background(), observation(), reply); !errors.Is(err, handoff.Unknown) || len(h.delivered) != 0 {
			t.Fatal(name, "reply delivered the terminal", err, h.delivered)
		}
	}
}
