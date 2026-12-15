package session

import (
	"context"
	"errors"
	"testing"
)

// observe arms the current slot's status expectation and observes it.
func (c *checkHarness) observe(handle SlotHandle, query *string) (*ObserveVerificationResult, error) {
	return c.service.ObserveVerification(context.Background(), ObserveVerificationQuery{Slot: handle, Binding: c.binding, CheckID: query})
}

func TestObserveVerificationDisclosesUnderOneCatalogueLeaseThenAcknowledges(t *testing.T) {
	c := newCheckHarness(t, true)
	c.slot().opened.Execution.TurnID = "turn-1"
	c.slot().expectedStatusCheckID, c.slot().statusSendRecorded = testCheck, true
	var out *ObserveVerificationResult
	err := c.waits(func() error {
		var err error
		out, err = c.observe(c.slot(), nil)
		return err
	})
	if err != nil || out.Disclosure != "state of runtime turn-1" || out.CheckID == nil || *out.CheckID != testCheck || c.slot().statusCheckID != testCheck {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take(), "admit first catalogue=true held=true", "disclose first turn runtime held=true")
	// The host observation echoes the acknowledged ID it asks for and
	// changes nothing.
	id := testCheck
	if out, err = c.observe(nil, &id); err != nil || out.CheckID == nil || *out.CheckID != testCheck {
		t.Fatal("host echo", out, err)
	}
	c.slot().statusCheckID = ""
	if out, err = c.observe(nil, &id); err != nil || out.CheckID != nil || c.slot().statusCheckID != "" {
		t.Fatal("host acknowledged", out, err)
	}
}

func TestObserveVerificationRefusesBeforeAnyEffectAndAcknowledgesNothingOnFailure(t *testing.T) {
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness) (SlotHandle, *string)
	}{
		{"no slot", func(c *checkHarness) (SlotHandle, *string) {
			slot := c.slot()
			c.service.current = nil
			return slot, nil
		}},
		{"no slot host", func(c *checkHarness) (SlotHandle, *string) { c.service.current = nil; return nil, nil }},
		{"another slot", func(c *checkHarness) (SlotHandle, *string) {
			copy := *c.slot()
			return &copy, nil
		}},
		{"closing", func(c *checkHarness) (SlotHandle, *string) { c.slot().closing = true; return c.slot(), nil }},
		{"startup uncertain", func(c *checkHarness) (SlotHandle, *string) { c.slot().startupUncertain = true; return nil, nil }},
		{"other binding", func(c *checkHarness) (SlotHandle, *string) { c.binding.RuntimeID = "other"; return c.slot(), nil }},
		{"no verifier", func(c *checkHarness) (SlotHandle, *string) { c.service.verifier = nil; return c.slot(), nil }},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			c.slot().expectedStatusCheckID = testCheck
			handle, query := row.prepare(c)
			if out, err := c.observe(handle, query); !errors.Is(err, errUnavailable) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take())
		})
	}
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness)
		calls   []string
	}{
		{"lease refused", func(c *checkHarness) { c.verifier.admitErr = errors.New("lease") }, []string{"admit first catalogue=true held=true"}},
		{"disclosure failed", func(c *checkHarness) { c.verifier.discloseErr = errors.New("disclosure") },
			[]string{"admit first catalogue=true held=true", "disclose first turn runtime held=true"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			c.slot().expectedStatusCheckID = testCheck
			row.prepare(c)
			id := testCheck
			if out, err := c.observe(c.slot(), &id); err == nil || errors.Is(err, errUnavailable) || out != nil || c.slot().statusCheckID != "" {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
}

// NF-1512-SCOPE: after Close and Open, the closed slot's socket handle is
// refused even though the new slot has the same binding and an armed check
// its exact ID names; the new slot's own handle acknowledges it.
func TestObserveVerificationOfAClosedSlotIsRefusedAfterReopen(t *testing.T) {
	c := newCheckHarness(t, true)
	old := c.slot()
	if _, err := c.close("close", nil); err != nil {
		t.Fatal(err)
	}
	current := c.slot()
	current.expectedStatusCheckID = testCheck
	c.calls.take()
	id := testCheck
	if out, err := c.observe(old, &id); !errors.Is(err, errUnavailable) || out != nil || current.statusCheckID != "" {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take())
	if out, err := c.observe(current, &id); err != nil || out.CheckID == nil || current.statusCheckID != testCheck {
		t.Fatal("the new slot's own socket", out, err)
	}
}
