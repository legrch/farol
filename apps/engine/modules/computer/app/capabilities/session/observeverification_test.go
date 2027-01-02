package session

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/tests/support/refusal"
)

// held reports whether the admission is taken by an operation.
func held(a *fake.Admission) bool {
	enters, leaves := a.Counts()
	return enters > leaves
}

// verifierDouble records each lease admission and disclosure.
type verifierDouble struct {
	calls       *calls
	admission   *fake.Admission
	admitErr    error
	discloseErr error
}

func (v *verifierDouble) AdmitVerification(_ context.Context, a parts) (capabilityport.VerificationLease, error) {
	v.calls.add("admit %s held=%v", a.name, held(v.admission))
	if v.admitErr != nil {
		return nil, v.admitErr
	}
	return leaseDouble{
		name:     a.name,
		verifier: v,
	}, nil
}

func (v *verifierDouble) Prepare(_ context.Context, generation string) func() {
	v.calls.add("prepare %s held=%v", generation, held(v.admission))
	return func() {
		v.calls.add("confirm %s held=%v", generation, held(v.admission))
	}
}

// leaseDouble is a lease the verifier admitted for the attachment name.
type leaseDouble struct {
	name     string
	verifier *verifierDouble
}

func (l leaseDouble) Binding() authority.Binding {
	return authority.Binding{}
}

// WithSnapshot is read once for each final disclosure.
func (l leaseDouble) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	participant := params.ParticipantID
	inspect := params.Inspect

	l.verifier.calls.add("disclose %s %s held=%v", l.name, participant, held(l.verifier.admission))
	if l.verifier.discloseErr != nil {
		return l.verifier.discloseErr
	}
	return inspect(authority.Snapshot{})
}

// checkExecution is what the checked slot runs for.
var checkExecution = identity.Execution{
	OwnerID:       "owner",
	SessionID:     "session",
	TaskID:        "task",
	TaskEpoch:     "1",
	ParticipantID: "participant",
	TurnID:        "turn",
	Generation:    "1",
}

type checkHarness struct {
	*harness
	verifier *verifierDouble
}

// newCheckHarness opens one slot that answers an observation.
func newCheckHarness(t *testing.T) *checkHarness {
	t.Helper()
	h := newHarness(t)
	c := &checkHarness{
		harness: h,
		verifier: &verifierDouble{
			calls:     h.calls,
			admission: h.admission,
		},
	}
	h.service.verifier, h.service.confirmations = c.verifier, c.verifier
	c.slot()
	h.calls.take()
	return c
}

func (c *checkHarness) slot() *Slot[parts] {
	if c.service.current == nil {
		slot := c.started("first", func(ctx context.Context) { <-ctx.Done() })
		slot.opened.Execution = checkExecution
		return slot
	}
	return c.service.current
}

// waits requires call to wait for the held admission and returns its error
// after release.
func (c *checkHarness) waits(call func() error) error {
	c.t.Helper()
	c.admission.Hold()
	done := make(chan error, 1)
	go func() { done <- call() }()
	bound, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := c.admission.AwaitWaiting(bound, 1); err != nil {
		c.t.Fatal("the call did not wait for the admission", err)
	}
	c.admission.Release()
	return <-done
}

// disclosed is what one observation answered.
type disclosed struct {
	State identity.VerificationState
}

// observe observes the current slot.
func (c *checkHarness) observe(handle SlotHandle) (*disclosed, error) {
	state, err := c.service.ObserveVerification(context.Background(), handle, c.binding)
	if err != nil {
		if state != (identity.VerificationState{}) {
			panic("a refusal disclosed a state")
		}
		return nil, err
	}
	return &disclosed{State: state}, nil
}

// The socket's own observation is recorded, once the admission is left.
func TestAnObservationOnTheSocketIsConfirmedAfterTheAdmission(t *testing.T) {
	c := newCheckHarness(t)
	var out *disclosed
	err := c.waits(func() error {
		var err error
		out, err = c.observe(c.slot())
		return err
	})
	if err != nil || out.State.Binding != c.binding {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take(), "prepare 7 held=false", "admit first held=true", "disclose first participant held=true", "confirm 7 held=false")
}

func TestLocalSocketVerifiesWithoutConfirmingChatGPT(t *testing.T) {
	v := &verifierDouble{}
	h := newHarnessWith(t, func(d *Deps[parts]) {
		localSession(d)
		d.Verifier = v
	})
	v.calls, v.admission = h.calls, h.admission
	d := h.dependencies(h.lifetime, func() {})
	localSession(&d)
	d.Verifier, d.Confirmations = v, v
	if service, err := New(d); service != nil || !errors.Is(err, errDependencies) {
		t.Fatal("accepted ChatGPT confirmation on a local socket", err)
	}
	c := &checkHarness{
		harness:  h,
		verifier: v,
	}
	slot := c.slot()
	h.calls.take()
	if out, err := c.observe(slot); err != nil || out.State.Binding != c.binding {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take(), "admit first held=true", "disclose first participant held=true")
}

// The host's own observation says nothing of ChatGPT.
func TestTheHostsObservationConfirmsNothing(t *testing.T) {
	c := newCheckHarness(t)
	if out, err := c.observe(nil); err != nil || out.State.Binding != c.binding {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take(), "admit first held=true", "disclose first participant held=true")
}

func TestObserveVerificationRefusesBeforeAnyEffectAndDisclosesNothingOnFailure(t *testing.T) {
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness) SlotHandle
	}{
		{"no slot", func(c *checkHarness) SlotHandle {
			slot := c.slot()
			c.service.current = nil
			return slot
		}},
		{"no slot host", func(c *checkHarness) SlotHandle { c.service.current = nil; return nil }},
		{"another slot", func(c *checkHarness) SlotHandle {
			copy := *c.slot()
			return &copy
		}},
		{"closing", func(c *checkHarness) SlotHandle { c.slot().closing = true; return c.slot() }},
		{"startup uncertain", func(c *checkHarness) SlotHandle { c.slot().startupUncertain = true; return nil }},
		{"other binding", func(c *checkHarness) SlotHandle { c.binding.RuntimeID = "other"; return c.slot() }},
		{"no verifier", func(c *checkHarness) SlotHandle { c.service.verifier = nil; return c.slot() }},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t)
			handle := row.prepare(c)
			if out, err := c.observe(handle); !refusal.Is(err, workspace.Unavailable()) || out != nil {
				t.Fatal(out, err)
			}
			if handle != nil {
				requireCalls(t, c.calls.take(), "prepare 7 held=false")
			} else {
				requireCalls(t, c.calls.take())
			}
		})
	}
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness)
		calls   []string
	}{
		{"lease refused", func(c *checkHarness) { c.verifier.admitErr = errors.New("lease") }, []string{"admit first held=true"}},
		{"disclosure failed", func(c *checkHarness) { c.verifier.discloseErr = errors.New("disclosure") },
			[]string{"admit first held=true", "disclose first participant held=true"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t)
			row.prepare(c)
			if out, err := c.observe(c.slot()); err == nil || errors.As(err, new(*domain.WorkspaceFailure)) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take(), append([]string{"prepare 7 held=false"}, row.calls...)...)
		})
	}
}

// NF-1512-SCOPE: after Close and Open, the closed slot's socket handle is
// refused even though the new slot has the same binding; the new slot's own
// handle is answered.
func TestObserveVerificationOfAClosedSlotIsRefusedAfterReopen(t *testing.T) {
	c := newCheckHarness(t)
	old := c.slot()
	if _, err := c.close("close", nil); err != nil {
		t.Fatal(err)
	}
	current := c.slot()
	c.calls.take()
	if out, err := c.observe(old); !refusal.Is(err, workspace.Unavailable()) || out != nil {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take(), "prepare 7 held=false")
	if out, err := c.observe(current); err != nil || out.State.Binding != c.binding {
		t.Fatal("the new slot's own socket", out, err)
	}
}
