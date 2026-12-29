package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestConfirmCheckReturnsTheCorrelationOfTheAcknowledgedCheck(t *testing.T) {
	confirmed := func(c *checkHarness) {
		c.arm(testParent, testCheck)
		c.slot().statusCheckID = testCheck
	}
	t.Run("status", func(t *testing.T) {
		c := newCheckHarness(t, true)
		confirmed(c)
		before := c.state()
		var out *ConfirmCheckResult
		err := c.waits(func() error {
			var err error
			out, err = c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)})
			return err
		})
		want, _ := connector.CheckCorrelation(testParent, digestOf("scope"), testCheck, c.proofDigest(), c.binding.RuntimeID)
		if err != nil || out.Digest != want || c.state() != before {
			t.Fatal(out, err)
		}
		requireCalls(t, c.calls.take(), "store held=true", "proof held=true")
	})
	t.Run("bootstrap", func(t *testing.T) {
		c := newCheckHarness(t, false)
		c.arm(testParent, "")
		c.prove()
		out, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Bootstrap, "")})
		want, _ := connector.CheckCorrelation(testParent, digestOf("scope"), "", c.proofDigest(), c.binding.RuntimeID)
		if err != nil || out.Digest != want {
			t.Fatal(out, err)
		}
	})
	t.Run("before the admission", func(t *testing.T) {
		c := newCheckHarness(t, true)
		for name, change := range map[string]func(*connector.Scope){
			"invalid scope":      func(s *connector.Scope) { s.Model = "other" },
			"no document digest": func(s *connector.Scope) { s.DocumentDigest = "" },
		} {
			scope := c.scope(connector.Status, testCheck)
			change(&scope)
			if err := c.unadmitted(func() error {
				_, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: scope})
				return err
			}); !errors.Is(err, errUnavailable) {
				t.Fatal(name, err)
			}
		}
	})
	storeOnly, both := []string{"store held=true"}, []string{"store held=true", "proof held=true"}
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness, q *ConfirmCheckQuery)
		calls   []string
	}{
		{"store failure", func(c *checkHarness, _ *ConfirmCheckQuery) { c.store.err = errors.New("store") }, storeOnly},
		{"other generation", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.ComputerGeneration = "4" }, storeOnly},
		{"no slot", func(c *checkHarness, _ *ConfirmCheckQuery) { c.service.current = nil }, storeOnly},
		{"closing", func(c *checkHarness, _ *ConfirmCheckQuery) { c.slot().closing = true }, storeOnly},
		{"startup uncertain", func(c *checkHarness, _ *ConfirmCheckQuery) { c.slot().startupUncertain = true }, storeOnly},
		{"other parent", func(_ *checkHarness, q *ConfirmCheckQuery) { q.ParentID = "other" }, storeOnly},
		{"other challenge", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.ChallengeDigest = digestOf("other") }, storeOnly},
		{"other build", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.BuildID = digestOf("other") }, storeOnly},
		{"other backend generation", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.BackendGeneration = "other" }, storeOnly},
		{"other runtime", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.RuntimeID = "other" }, storeOnly},
		{"other connector generation", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.ConnectorGeneration = "8" }, storeOnly},
		{"no owner", func(c *checkHarness, _ *ConfirmCheckQuery) { c.verifier.owner = nil }, storeOnly},
		{"owner failure is mapped", func(c *checkHarness, _ *ConfirmCheckQuery) { c.owner.err = errors.New("pending") }, both},
		{"no proof", func(c *checkHarness, _ *ConfirmCheckQuery) { c.owner.proof = nil }, both},
		{"other workspace", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.WorkspaceID = "other" }, storeOnly},
		{"other attachment", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.AttachmentDigest = digestOf("other") }, storeOnly},
		{"other check", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.CheckID = testOther }, storeOnly},
		{"bootstrap scope of the armed status check", func(c *checkHarness, q *ConfirmCheckQuery) { q.Scope = c.scope(connector.Bootstrap, "") }, storeOnly},
		{"not acknowledged", func(c *checkHarness, _ *ConfirmCheckQuery) { c.slot().statusCheckID = "" }, both},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			confirmed(c)
			q := ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)}
			row.prepare(c, &q)
			before := c.state()
			if out, err := c.service.ConfirmCheck(context.Background(), q); !errors.Is(err, errUnavailable) || out != nil || c.state() != before {
				t.Fatal(out, err, c.state())
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
	// B-CONFIRM-SCOPE: a confirmation must name the exact armed scope. Each
	// row changes one field of the acknowledged check's scope; a missing
	// document digest refuses before the admission, any other change after
	// the Store read and before the proof is read.
	for _, row := range scopeVariations {
		t.Run("armed scope "+row.field, func(t *testing.T) {
			c := newCheckHarness(t, true)
			confirmed(c)
			q := ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)}
			row.vary(&q.Scope)
			before, armed := c.state(), c.slot().checkScope
			if out, err := c.service.ConfirmCheck(context.Background(), q); !errors.Is(err, errUnavailable) || out != nil || c.state() != before || c.slot().checkScope != armed {
				t.Fatal(out, err, c.state())
			}
			if q.Scope.DocumentDigest == "" {
				requireCalls(t, c.calls.take())
			} else {
				requireCalls(t, c.calls.take(), storeOnly...)
			}
		})
	}
	// B-CONFIRM-SCOPE: a Bootstrap confirmation of an armed Status check
	// whose Send is neither recorded nor acknowledged names the same parent,
	// endpoint, workspace and challenge, and is still refused.
	t.Run("bootstrap scope before acknowledgement", func(t *testing.T) {
		c := newCheckHarness(t, true)
		c.arm(testParent, testCheck)
		before, armed := c.state(), c.slot().checkScope
		if out, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Bootstrap, "")}); !errors.Is(err, errUnavailable) || out != nil || c.state() != before || c.slot().checkScope != armed {
			t.Fatal("a Bootstrap confirmation of an armed Status check", out, err, c.state())
		}
		requireCalls(t, c.calls.take(), storeOnly...)
	})
}

// NF-1512-SCOPE: after Close and an Open of another runtime whose slot is
// armed with the same parent and check, Arm, Record, Confirm and Retire
// requests naming the closed slot's endpoint are refused and change nothing.
func TestCheckRequestsNamingAClosedSlotAreRefusedAfterReopen(t *testing.T) {
	c := newCheckHarness(t, true)
	old := c.scope(connector.Status, testCheck)
	c.arm(testParent, testCheck)
	if _, err := c.close("close", nil); err != nil {
		t.Fatal(err)
	}
	c.binding.RuntimeID = "runtime-b"
	c.transport.endpoint.Binding = c.binding
	c.slot().challengeDigest = digestOf("challenge")
	c.arm(testParent, testCheck)
	armed, armedScope := c.state(), c.slot().checkScope
	if _, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: old}); !errors.Is(err, errUnavailable) || c.state() != armed || c.slot().checkScope != armedScope {
		t.Fatal("record", err, c.state())
	}
	c.slot().statusCheckID, c.slot().statusSendRecorded = testCheck, true
	before := c.state()
	if _, err := c.service.ArmCheck(context.Background(), ArmCheckCommand{ParentID: "fresh", CheckID: testCheck, Scope: old}); !errors.Is(err, errUnavailable) {
		t.Fatal("arm", err)
	}
	if out, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: old}); !errors.Is(err, errUnavailable) || out != nil {
		t.Fatal("confirm", out, err)
	}
	if _, err := c.service.RetireCheck(context.Background(), RetireCheckCommand{ParentID: testParent, Scope: old}); !errors.Is(err, errUnavailable) {
		t.Fatal("retire", err)
	}
	if c.state() != before {
		t.Fatal("a closed slot's request changed the new slot", c.state())
	}
	current := c.scope(connector.Status, testCheck)
	if out, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: current}); err != nil || out.Digest == "" {
		t.Fatal("the new slot's own confirmation", err)
	}
}
