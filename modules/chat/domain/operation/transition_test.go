package operation

import (
	"errors"
	"strings"
	"testing"
	"time"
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
	completed := Result{State: Completed, Deltas: 3}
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
		return Prepare(Journal{}, held, found, one, Readonly, now)
	}, answer{to: Prepared}, repeated, refused(ErrActive), refused(ErrActive), answer{to: Prepared})
	step("prepare another", func(held Record, found bool) (Record, bool, error) {
		return Prepare(Journal{}, held, found, other, Readonly, now)
	}, answer{to: Prepared}, refused(ErrActive), refused(ErrActive), refused(ErrActive), answer{to: Prepared})
	step("prepare as another kind", func(held Record, found bool) (Record, bool, error) {
		return Prepare(Journal{}, held, found, one, Attachment, now)
	}, answer{to: Prepared}, refused(ErrActive), refused(ErrActive), refused(ErrActive), answer{to: Prepared})
	step("prepare an attempt", func(held Record, found bool) (Record, bool, error) {
		return Prepare(Journal{Attempt: one}, held, found, one, Readonly, now)
	}, answer{to: Prepared}, refused(ErrActive), refused(ErrActive), refused(ErrActive), refused(ErrActive))
	step("intend", func(held Record, found bool) (Record, bool, error) {
		return Intend(held, found, one, now)
	}, refused(ErrNotFound), answer{to: Intended}, repeated, refused(ErrTransition), refused(ErrTransition))
	step("retain", func(held Record, found bool) (Record, bool, error) {
		return Retain(Journal{}, held, found, one, completed, now)
	}, refused(ErrNotFound), refused(ErrTransition), answer{to: Retained}, repeated, refused(ErrTransition))
	step("retain another result", func(held Record, found bool) (Record, bool, error) {
		return Retain(Journal{}, held, found, one, Result{State: Completed, Deltas: 4}, now)
	}, refused(ErrNotFound), refused(ErrTransition), answer{to: Retained}, refused(ErrConflict), refused(ErrTransition))
	step("refuse", func(held Record, found bool) (Record, bool, error) {
		return Refuse(held, found, one, Result{State: FailedBeforeSubmit}, now)
	}, refused(ErrNotFound), answer{to: Retained}, refused(ErrTransition), refused(ErrTransition), refused(ErrTransition))
	step("acknowledge", func(held Record, found bool) (Record, bool, error) {
		return Acknowledge(held, found, one, now)
	}, refused(ErrNotFound), refused(ErrTransition), refused(ErrTransition), answer{to: Acknowledged}, repeated)
	step("discard", func(held Record, found bool) (Record, bool, error) {
		return Discard(held, found, one, now)
	}, refused(ErrNotFound), answer{to: Acknowledged}, refused(ErrTransition), refused(ErrTransition), repeated)

	// Another operation's record is not this one, whatever its phase.
	for _, phase := range phases[1:] {
		for name, run := range map[string]func() (Record, bool, error){
			"intend": func() (Record, bool, error) { return Intend(in(phase), true, other, now) },
			"retain": func() (Record, bool, error) { return Retain(Journal{}, in(phase), true, other, completed, now) },
			"refuse": func() (Record, bool, error) {
				return Refuse(in(phase), true, other, Result{State: FailedBeforeSubmit}, now)
			},
			"acknowledge": func() (Record, bool, error) { return Acknowledge(in(phase), true, other, now) },
			"discard":     func() (Record, bool, error) { return Discard(in(phase), true, other, now) },
		} {
			if _, write, err := run(); write || !errors.Is(err, ErrNotFound) {
				t.Error(name, phase, err)
			}
		}
	}
}

func TestStepsRefuseValuesNoRecordHolds(t *testing.T) {
	bad := Result{State: Completed, Code: "lower"}
	for name, c := range map[string]struct {
		run  func() (Record, bool, error)
		want error
	}{
		"prepare no operation": {func() (Record, bool, error) { return Prepare(Journal{}, Record{}, false, "x", Readonly, now) }, ErrValue},
		"prepare no kind":      {func() (Record, bool, error) { return Prepare(Journal{}, Record{}, false, one, "x", now) }, ErrValue},
		"prepare another attempt": {func() (Record, bool, error) {
			return Prepare(Journal{Attempt: one}, Record{}, false, other, Readonly, now)
		}, ErrConflict},
		"prepare an attachment attempt": {func() (Record, bool, error) {
			return Prepare(Journal{Attempt: one}, Record{}, false, one, Attachment, now)
		}, ErrConflict},
		"intend": {func() (Record, bool, error) { return Intend(in(Prepared), true, "x", now) }, ErrValue},
		"retain": {func() (Record, bool, error) { return Retain(Journal{}, in(Intended), true, one, bad, now) }, ErrValue},
		"refuse": {func() (Record, bool, error) {
			return Refuse(in(Prepared), true, one, Result{State: NotAuthenticated, Code: "x"}, now)
		}, ErrValue},
		"refuse done": {func() (Record, bool, error) { return Refuse(in(Prepared), true, one, Result{State: Completed}, now) }, ErrTransition},
	} {
		if next, write, err := c.run(); write || next != (Record{}) || !errors.Is(err, c.want) {
			t.Error(name, err)
		}
	}
}

func TestARequestOnlySentIsADeepTestResultAlone(t *testing.T) {
	sent, deep := Result{State: SendRequested}, Journal{Attempt: one}
	next, write, err := Retain(deep, in(Intended), true, one, sent, now)
	if err != nil || !write || next.Result != sent {
		t.Fatal(next, write, err)
	}
	if _, write, err := Retain(deep, next, true, one, sent, now); err != nil || write {
		t.Fatal("its repeat", write, err)
	}
	attachment := in(Intended)
	attachment.Kind = Attachment
	for name, c := range map[string]struct {
		journal Journal
		held    Record
		result  Result
	}{
		"the shared journal": {Journal{}, in(Intended), sent},
		"an attachment":      {deep, attachment, sent},
		"a code":             {deep, in(Intended), Result{State: SendRequested, Code: "A"}},
		"a delta":            {deep, in(Intended), Result{State: SendRequested, Deltas: 1}},
		"a character":        {deep, in(Intended), Result{State: SendRequested, Characters: 1}},
		"a file":             {deep, in(Intended), Result{State: SendRequested, Attachments: 1}},
		"a byte":             {deep, in(Intended), Result{State: SendRequested, Bytes: 1}},
		"a cleanup":          {deep, in(Intended), Result{State: SendRequested, Cleanup: Removed}},
	} {
		if _, write, err := Retain(c.journal, c.held, true, one, c.result, now); write || !errors.Is(err, ErrTransition) {
			t.Error(name, err)
		}
	}
}

func TestARefusalBeforeDispatchKeepsNoAttachmentFacts(t *testing.T) {
	given := Result{State: NotAuthenticated, Code: "A", Deltas: 1, Attachments: 9, Bytes: -1, Cleanup: "x"}
	next, write, err := Refuse(in(Prepared), true, one, given, now)
	want := Result{State: NotAuthenticated, Code: "A", Deltas: 1}
	if err != nil || !write || next.Result != want || !next.HasResult || next.Phase != Retained {
		t.Fatal(next, write, err)
	}
}

func TestARetainedPhaseWithoutAResultIsNeitherRepeatedNorAcknowledged(t *testing.T) {
	foreign := in(Retained)
	foreign.Result, foreign.HasResult = Result{}, false
	if _, write, err := Retain(Journal{}, foreign, true, one, Result{State: Completed}, now); write || !errors.Is(err, ErrConflict) {
		t.Fatal(write, err)
	}
	if _, write, err := Acknowledge(foreign, true, one, time.Time{}); write || !errors.Is(err, ErrTransition) {
		t.Fatal(write, err)
	}
}
