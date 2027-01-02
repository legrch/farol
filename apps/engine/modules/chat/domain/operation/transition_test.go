package operation

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// answer is what one step says of one stored phase: the phase to write, "" for
// nothing to write, or the refusal.
type answer struct {
	to      Phase
	refusal error
}

var repeated = answer{}

func refused(err error) answer { return answer{refusal: err} }

// Every step over every phase, and over nothing.
func TestEveryStepOverEveryPhase(t *testing.T) {
	completed := Result{
		State:  Completed,
		Deltas: 3,
	}
	phases := []Phase{"", Prepared, Intended, Retained, Acknowledged}
	step := func(name string, run func(Record, bool) (Record, bool, error), want ...answer) {
		t.Helper()
		for i, phase := range phases {
			held, found := in(phase), phase != ""
			if !found {
				held = Record{}
			}
			next, write, err := run(held, found)
			c := want[i]
			switch {
			case !errors.Is(err, c.refusal):
				t.Error(name, phase, err)
			case c.refusal != nil && (write || next != (Record{})):
				t.Error(name, phase, "a refusal answers nothing", next, write)
			case c.refusal == nil && c.to == "" && (write || next != held):
				t.Error(name, phase, "nothing to write", next, write)
			case c.to != "" && (!write || next.Phase != c.to || !next.Updated.Equal(now) || !next.Valid()):
				t.Error(name, phase, "to", c.to, next, write)
			case c.to != "" && found && !strings.HasPrefix(name, "prepare") && !next.Created.Equal(made):
				t.Error(name, phase, "the creation time moved", next)
			}
		}
	}
	step("prepare", func(held Record, found bool) (Record, bool, error) {
		return Prepare(held, found, one, Readonly, now)
	}, answer{to: Prepared}, repeated, refused(domain.ErrOperationActive), refused(domain.ErrOperationActive), refused(domain.ErrOperationConflict))
	step("prepare another", func(held Record, found bool) (Record, bool, error) {
		return Prepare(held, found, other, Readonly, now)
	}, answer{to: Prepared}, refused(domain.ErrOperationActive), refused(domain.ErrOperationActive), refused(domain.ErrOperationActive), answer{to: Prepared})
	step("prepare as another kind", func(held Record, found bool) (Record, bool, error) {
		return Prepare(held, found, one, Attachment, now)
	}, answer{to: Prepared}, refused(domain.ErrOperationActive), refused(domain.ErrOperationActive), refused(domain.ErrOperationActive), refused(domain.ErrOperationConflict))
	step("intend", func(held Record, found bool) (Record, bool, error) {
		return Intend(held, found, one, now)
	}, refused(domain.ErrOperationNotFound), answer{to: Intended}, repeated, refused(domain.ErrOperationTransition), refused(domain.ErrOperationTransition))
	step("retain", func(held Record, found bool) (Record, bool, error) {
		return Retain(held, found, one, completed, now)
	}, refused(domain.ErrOperationNotFound), refused(domain.ErrOperationTransition), answer{to: Retained}, repeated, refused(domain.ErrOperationTransition))
	step("retain another result", func(held Record, found bool) (Record, bool, error) {
		return Retain(held, found, one, Result{
			State:  Completed,
			Deltas: 4,
		}, now)
	}, refused(domain.ErrOperationNotFound), refused(domain.ErrOperationTransition), answer{to: Retained}, refused(domain.ErrOperationConflict), refused(domain.ErrOperationTransition))
	step("refuse", func(held Record, found bool) (Record, bool, error) {
		return Refuse(held, found, one, Result{State: FailedBeforeSubmit}, now)
	}, refused(domain.ErrOperationNotFound), answer{to: Retained}, refused(domain.ErrOperationTransition), refused(domain.ErrOperationTransition), refused(domain.ErrOperationTransition))
	step("acknowledge", func(held Record, found bool) (Record, bool, error) {
		return Acknowledge(held, found, one, now)
	}, refused(domain.ErrOperationNotFound), refused(domain.ErrOperationTransition), refused(domain.ErrOperationTransition), answer{to: Acknowledged}, repeated)
	step("discard", func(held Record, found bool) (Record, bool, error) {
		return Discard(held, found, one, now)
	}, refused(domain.ErrOperationNotFound), answer{to: Acknowledged}, refused(domain.ErrOperationTransition), refused(domain.ErrOperationTransition), repeated)

	// Another operation's record is not this one, whatever its phase.
	for _, phase := range phases[1:] {
		for name, run := range map[string]func() (Record, bool, error){
			"intend": func() (Record, bool, error) { return Intend(in(phase), true, other, now) },
			"retain": func() (Record, bool, error) { return Retain(in(phase), true, other, completed, now) },
			"refuse": func() (Record, bool, error) {
				return Refuse(in(phase), true, other, Result{State: FailedBeforeSubmit}, now)
			},
			"acknowledge": func() (Record, bool, error) { return Acknowledge(in(phase), true, other, now) },
			"discard":     func() (Record, bool, error) { return Discard(in(phase), true, other, now) },
		} {
			if _, write, err := run(); write || !errors.Is(err, domain.ErrOperationNotFound) {
				t.Error(name, phase, err)
			}
		}
	}
}

func TestStepsRefuseValuesNoRecordHolds(t *testing.T) {
	bad := Result{
		State: Completed,
		Code:  "lower",
	}
	for name, c := range map[string]struct {
		run  func() (Record, bool, error)
		want error
	}{
		"prepare no operation": {func() (Record, bool, error) { return Prepare(Record{}, false, "x", Readonly, now) }, domain.ErrOperationValue},
		"prepare no kind":      {func() (Record, bool, error) { return Prepare(Record{}, false, one, "x", now) }, domain.ErrOperationValue},
		"intend":               {func() (Record, bool, error) { return Intend(in(Prepared), true, "x", now) }, domain.ErrOperationValue},
		"retain":               {func() (Record, bool, error) { return Retain(in(Intended), true, one, bad, now) }, domain.ErrOperationValue},
		"refuse": {func() (Record, bool, error) {
			return Refuse(in(Prepared), true, one, Result{
				State: NotAuthenticated,
				Code:  "x",
			}, now)
		}, domain.ErrOperationValue},
		"refuse done": {func() (Record, bool, error) { return Refuse(in(Prepared), true, one, Result{State: Completed}, now) }, domain.ErrOperationTransition},
	} {
		if next, write, err := c.run(); write || next != (Record{}) || !errors.Is(err, c.want) {
			t.Error(name, err)
		}
	}
}

func TestARequestOnlySentIsNeverRetained(t *testing.T) {
	if _, write, err := Retain(in(Intended), true, one, Result{State: SendRequested}, now); write || !errors.Is(err, domain.ErrOperationTransition) {
		t.Fatal(write, err)
	}
}

func TestARefusalBeforeDispatchKeepsNoAttachmentFacts(t *testing.T) {
	given := Result{
		State:       NotAuthenticated,
		Code:        "A",
		Deltas:      1,
		Attachments: 9,
		Bytes:       -1,
		Cleanup:     "x",
	}
	next, write, err := Refuse(in(Prepared), true, one, given, now)
	want := Result{
		State:  NotAuthenticated,
		Code:   "A",
		Deltas: 1,
	}
	if err != nil || !write || next.Result != want || !next.HasResult || next.Phase != Retained {
		t.Fatal(next, write, err)
	}
}

func TestARetainedPhaseWithoutAResultIsNeitherRepeatedNorAcknowledged(t *testing.T) {
	foreign := in(Retained)
	foreign.Result, foreign.HasResult = Result{}, false
	if _, write, err := Retain(foreign, true, one, Result{State: Completed}, now); write || !errors.Is(err, domain.ErrOperationConflict) {
		t.Fatal(write, err)
	}
	if _, write, err := Acknowledge(foreign, true, one, time.Time{}); write || !errors.Is(err, domain.ErrOperationTransition) {
		t.Fatal(write, err)
	}
}

func TestAPreviewWithAnExistingAnswerCannotSendOrReplaceIt(t *testing.T) {
	held := in(Retained)
	held.Phase = Prepared
	if _, write, err := Intend(held, true, one, now); err != domain.ErrOperationConflict || write {
		t.Fatal(write, err)
	}
	if _, write, err := Refuse(held, true, one, Result{State: FailedBeforeSubmit}, now); err != domain.ErrOperationTransition || write {
		t.Fatal(write, err)
	}
}

func TestDeliveryOfAnUnknownAnswerNeverRenewsTheSend(t *testing.T) {
	held, _, _ := Recover(in(Intended), true, now)
	ack, _, err := Acknowledge(held, true, one, now)
	if err != nil || ack.Result.State != OutcomeUnknown {
		t.Fatal(ack, err)
	}
	if _, write, err := Prepare(ack, true, one, ack.Kind, now); err != domain.ErrOperationConflict || write {
		t.Fatal("delivery reopened the same operation", write, err)
	}
}
