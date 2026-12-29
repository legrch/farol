package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

func TestRetireCheckClearsTheMatchingCheckEvenOfAClosingSlot(t *testing.T) {
	const cleared = `parent="" expected="" ack="" send=false`
	retired := func(c *checkHarness) {
		c.arm(testParent, testCheck)
		c.slot().armed.Acknowledged, c.slot().armed.Sent = testCheck, true
	}
	t.Run("an empty request waits for the admission", func(t *testing.T) {
		c := newCheckHarness(t, true)
		retired(c)
		before, armed := c.state(), c.slot().armed.Scope
		err := c.waits(func() error {
			_, err := c.service.RetireCheck(context.Background(), RetireCheckCommand{})
			return err
		})
		if !errors.Is(err, errUnavailable) || c.state() != before || c.slot().armed.Scope != armed {
			t.Fatal(err, c.state())
		}
	})
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness, cmd *RetireCheckCommand)
		ok      bool
	}{
		{"no slot", func(c *checkHarness, _ *RetireCheckCommand) { c.service.current = nil }, false},
		{"other parent", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.ParentID = "other" }, false},
		{"other runtime", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.RuntimeID = "other" }, false},
		{"other backend generation", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.BackendGeneration = "other" }, false},
		{"other check", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.CheckID = testOther }, false},
		{"other build", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.BuildID = "other" }, true},
		{"other connector generation", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.ConnectorGeneration = "other" }, true},
		{"closing", func(c *checkHarness, _ *RetireCheckCommand) { c.slot().closing = true }, true},
		{"startup uncertain", func(c *checkHarness, _ *RetireCheckCommand) { c.slot().startupUncertain = true }, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			retired(c)
			cmd := RetireCheckCommand{ParentID: testParent, Scope: c.scope(check.Status, testCheck)}
			slot, armed := c.slot(), c.slot().armed.Scope
			if armed != cmd.Scope {
				t.Fatal("the armed scope is not kept", armed)
			}
			row.prepare(c, &cmd)
			before := c.state()
			_, err := c.service.RetireCheck(context.Background(), cmd)
			// A retirement clears the armed scope with the parent; a refusal
			// keeps it.
			if row.ok && (err != nil || c.state() != cleared || slot.armed.Scope != check.Scope{}) ||
				!row.ok && (!errors.Is(err, errUnavailable) || c.state() != before || slot.armed.Scope != armed) {
				t.Fatal(err, c.state(), slot.armed.Scope)
			}
			requireCalls(t, c.calls.take())
		})
	}
}
