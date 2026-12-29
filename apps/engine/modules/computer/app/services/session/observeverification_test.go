package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
	if err != nil || out.State.Binding != c.binding || out.State.Receipt == nil && out.State.CatalogueReceipt == nil || disclosedTurn(out.State) != "turn-1" || out.State.CheckID == nil || *out.State.CheckID != testCheck || c.slot().statusCheckID != testCheck {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take(), "admit first catalogue=true held=true", "proof held=true", "disclose first participant held=true")
	// The host observation echoes the acknowledged ID it asks for and
	// changes nothing.
	id := testCheck
	if out, err = c.observe(nil, &id); err != nil || out.State.CheckID == nil || *out.State.CheckID != testCheck {
		t.Fatal("host echo", out, err)
	}
	c.slot().statusCheckID = ""
	if out, err = c.observe(nil, &id); err != nil || out.State.CheckID != nil || c.slot().statusCheckID != "" {
		t.Fatal("host acknowledged", out, err)
	}
}

// The whole status acknowledgement table through the operation: only the
// slot's own socket acknowledges, and only the armed check, with its exact ID
// or argument-free once its Send is recorded and nothing is acknowledged yet.
// The host observation never acknowledges and echoes only the acknowledged
// armed ID it asks for. Moved from the boot test
// TestVerificationObservationAcknowledgesOnlyTheArmedCheck, whose rows with
// an acknowledgement other than the armed check no real sequence reaches.
func TestObserveVerificationAcknowledgesOnlyTheArmedCheck(t *testing.T) {
	for _, row := range []struct {
		name, expected, ack string
		send, socket        bool
		query, echo, after  string
	}{
		{"socket nothing armed", "", "", false, true, "", "", ""},
		{"socket nothing armed exact", "", "", false, true, testCheck, "", ""},
		{"socket argument-free before send", testCheck, "", false, true, "", "", ""},
		{"socket argument-free after send", testCheck, "", true, true, "", testCheck, testCheck},
		{"socket argument-free already acknowledged", testCheck, testCheck, true, true, "", "", testCheck},
		{"socket argument-free over another acknowledgement", testCheck, testOther, true, true, "", "", testOther},
		{"socket exact before send", testCheck, "", false, true, testCheck, testCheck, testCheck},
		{"socket exact again", testCheck, testCheck, false, true, testCheck, testCheck, testCheck},
		{"socket exact over another acknowledgement", testCheck, testOther, false, true, testCheck, testCheck, testCheck},
		{"socket other ID after send", testCheck, "", true, true, testOther, "", ""},
		{"host argument-free after send", testCheck, "", true, false, "", "", ""},
		{"host exact unacknowledged", testCheck, "", true, false, testCheck, "", ""},
		{"host exact acknowledged", testCheck, testCheck, true, false, testCheck, testCheck, testCheck},
		{"host argument-free acknowledged", testCheck, testCheck, true, false, "", "", testCheck},
		{"host other acknowledgement", testCheck, testOther, true, false, testOther, "", testOther},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			slot := c.slot()
			slot.checkParentID = testParent
			slot.expectedStatusCheckID, slot.statusCheckID, slot.statusSendRecorded = row.expected, row.ack, row.send
			var handle SlotHandle
			if row.socket {
				handle = slot
			}
			var query *string
			if row.query != "" {
				query = &row.query
			}
			out, err := c.observe(handle, query)
			if err != nil {
				t.Fatal(err)
			}
			echo := ""
			if out.State.CheckID != nil {
				echo = *out.State.CheckID
			}
			if echo != row.echo || slot.statusCheckID != row.after || slot.statusSendRecorded != row.send ||
				slot.expectedStatusCheckID != row.expected || slot.checkParentID != testParent {
				t.Fatalf("echo %q, %s", echo, c.state())
			}
		})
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
			[]string{"admit first catalogue=true held=true", "proof held=true", "disclose first participant held=true"}},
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
	if out, err := c.observe(current, &id); err != nil || out.State.CheckID == nil || current.statusCheckID != testCheck {
		t.Fatal("the new slot's own socket", out, err)
	}
}

// disclosedTurn is the turn whose receipt is disclosed.
func disclosedTurn(state connector.VerificationState) string {
	if state.CatalogueReceipt != nil {
		return state.CatalogueReceipt.Execution.TurnID
	}
	return state.Receipt.Execution.TurnID
}
