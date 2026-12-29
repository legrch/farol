package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestArmCheckReadsTheStoreFirstAndReplacesTheSlotCheck(t *testing.T) {
	t.Run("status replaces an acknowledged sent check", func(t *testing.T) {
		c := newCheckHarness(t, true)
		c.arm("earlier", testOther)
		c.slot().statusCheckID, c.slot().statusSendRecorded = testOther, true
		err := c.waits(func() error {
			_, err := c.service.ArmCheck(context.Background(), ArmCheckCommand{ParentID: testParent, CheckID: testCheck, Scope: c.scope(connector.Status, testCheck)})
			return err
		})
		if err != nil || c.state() != `parent="parent" expected="11111111-1111-4111-8111-111111111111" ack="" send=false` {
			t.Fatal(err, c.state())
		}
		requireCalls(t, c.calls.take(), "store held=true", "proof held=true")
	})
	t.Run("bootstrap clears the expectation", func(t *testing.T) {
		c := newCheckHarness(t, false)
		c.slot().expectedStatusCheckID, c.slot().statusCheckID, c.slot().statusSendRecorded, c.slot().checkParentID = testOther, testOther, true, "earlier"
		if _, err := c.service.ArmCheck(context.Background(), ArmCheckCommand{ParentID: testParent, Scope: c.scope(connector.Bootstrap, "")}); err != nil ||
			c.state() != `parent="parent" expected="" ack="" send=false` {
			t.Fatal(err, c.state())
		}
	})
	t.Run("before the admission", func(t *testing.T) {
		for name, change := range map[string]func(*ArmCheckCommand){
			"invalid scope":      func(cmd *ArmCheckCommand) { cmd.Scope.Model = "other" },
			"no document digest": func(cmd *ArmCheckCommand) { cmd.Scope.DocumentDigest = "" },
			"no parent":          func(cmd *ArmCheckCommand) { cmd.ParentID = "" },
		} {
			c := newCheckHarness(t, true)
			cmd := ArmCheckCommand{ParentID: testParent, CheckID: testCheck, Scope: c.scope(connector.Status, testCheck)}
			change(&cmd)
			err := c.unadmitted(func() error { _, err := c.service.ArmCheck(context.Background(), cmd); return err })
			if !errors.Is(err, errUnavailable) || len(c.calls.take()) != 0 {
				t.Fatal(name, err)
			}
		}
	})
	owner := errors.New("pending")
	storeOnly, both := []string{"store held=true"}, []string{"store held=true", "proof held=true"}
	for _, row := range []struct {
		name    string
		proven  bool
		mode    connector.Mode
		prepare func(c *checkHarness, cmd *ArmCheckCommand)
		want    error
		calls   []string
	}{
		{"store failure", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.store.err = errors.New("store") }, errUnavailable, storeOnly},
		{"approval absent", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.store.absent = true }, errUnavailable, storeOnly},
		{"other generation", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.ComputerGeneration = "4" }, errUnavailable, storeOnly},
		{"no slot", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.service.current = nil }, errUnavailable, storeOnly},
		{"closing", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.slot().closing = true }, errUnavailable, storeOnly},
		{"startup uncertain", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.slot().startupUncertain = true }, errUnavailable, storeOnly},
		{"no owner", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.verifier.owner = nil }, errUnavailable, storeOnly},
		{"same parent", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.slot().checkParentID = testParent }, errUnavailable, storeOnly},
		{"other check ID", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.CheckID = testOther }, errUnavailable, storeOnly},
		{"other challenge", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.ChallengeDigest = digestOf("other") }, errUnavailable, storeOnly},
		{"other build", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.BuildID = digestOf("other") }, errUnavailable, storeOnly},
		{"other backend generation", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.BackendGeneration = "other" }, errUnavailable, storeOnly},
		{"other runtime", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.RuntimeID = "other" }, errUnavailable, storeOnly},
		{"other connector generation", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.ConnectorGeneration = "8" }, errUnavailable, storeOnly},
		{"owner failure is unmapped", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.owner.err = owner }, owner, both},
		{"status without proof", false, connector.Status, func(*checkHarness, *ArmCheckCommand) {}, errUnavailable, both},
		{"other attachment", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.AttachmentDigest = digestOf("other") }, errUnavailable, both},
		{"other workspace", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.WorkspaceID = "other" }, errUnavailable, both},
		{"bootstrap with proof", true, connector.Bootstrap, func(*checkHarness, *ArmCheckCommand) {}, errUnavailable, both},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, row.proven)
			id := testCheck
			if row.mode == connector.Bootstrap {
				id = ""
			}
			cmd := ArmCheckCommand{ParentID: testParent, CheckID: id, Scope: c.scope(row.mode, id)}
			row.prepare(c, &cmd)
			before := c.state()
			if _, err := c.service.ArmCheck(context.Background(), cmd); !errors.Is(err, row.want) || c.state() != before {
				t.Fatal(err, c.state())
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
}
