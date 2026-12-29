package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// observe observes the current slot.
func (c *checkHarness) observe(handle SlotHandle) (*ObserveVerificationResult, error) {
	return c.service.ObserveVerification(context.Background(), ObserveVerificationQuery{Slot: handle, Binding: c.binding})
}

func TestObserveVerificationDisclosesUnderOneCatalogueLease(t *testing.T) {
	c := newCheckHarness(t, true)
	c.slot().opened.Execution.TurnID = "turn-1"
	var out *ObserveVerificationResult
	err := c.waits(func() error {
		var err error
		out, err = c.observe(c.slot())
		return err
	})
	if err != nil || out.State.Binding != c.binding || out.State.Receipt == nil && out.State.CatalogueReceipt == nil || disclosedTurn(out.State) != "turn-1" {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take(), "admit first catalogue=true held=true", "proof held=true", "disclose first participant held=true")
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
			c := newCheckHarness(t, true)
			handle := row.prepare(c)
			if out, err := c.observe(handle); !errors.Is(err, errUnavailable) || out != nil {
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
			[]string{"admit first catalogue=true held=true", "proof held=true", "disclose first participant held=true"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			row.prepare(c)
			if out, err := c.observe(c.slot()); err == nil || errors.Is(err, errUnavailable) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
}

// NF-1512-SCOPE: after Close and Open, the closed slot's socket handle is
// refused even though the new slot has the same binding; the new slot's own
// handle is answered.
func TestObserveVerificationOfAClosedSlotIsRefusedAfterReopen(t *testing.T) {
	c := newCheckHarness(t, true)
	old := c.slot()
	if _, err := c.close("close", nil); err != nil {
		t.Fatal(err)
	}
	current := c.slot()
	c.calls.take()
	if out, err := c.observe(old); !errors.Is(err, errUnavailable) || out != nil {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take())
	if out, err := c.observe(current); err != nil || out.State.Binding != c.binding {
		t.Fatal("the new slot's own socket", out, err)
	}
}

// disclosedTurn is the turn whose receipt is disclosed.
func disclosedTurn(state wire.VerificationState) string {
	if state.CatalogueReceipt != nil {
		return state.CatalogueReceipt.Execution.TurnID
	}
	return state.Receipt.Execution.TurnID
}
