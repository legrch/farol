package session

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestRecordCheckSendRecordsOnlyTheArmedCheckOfTheBoundParent(t *testing.T) {
	c := newCheckHarness(t, true)
	c.arm(testParent, testCheck)
	before, armed := c.state(), c.slot().checkScope
	if armed != c.scope(connector.Status, testCheck) {
		t.Fatal("the armed scope is not kept", armed)
	}
	if err := c.unadmitted(func() error {
		_, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{Scope: connector.Scope{Mode: connector.Bootstrap}})
		return err
	}); err != nil || c.state() != before || c.slot().checkScope != armed {
		t.Fatal("bootstrap", err)
	}
	invalid := c.scope(connector.Status, testCheck)
	invalid.Model = "other"
	for name, cmd := range map[string]RecordCheckSendCommand{
		"invalid scope": {ParentID: testParent, Scope: invalid},
		"no parent":     {Scope: c.scope(connector.Status, testCheck)},
	} {
		if err := c.unadmitted(func() error { _, err := c.service.RecordCheckSend(context.Background(), cmd); return err }); !errors.Is(err, errUnavailable) || c.slot().checkScope != armed {
			t.Fatal(name, err)
		}
	}
	for name, cmd := range map[string]RecordCheckSendCommand{
		"other parent": {ParentID: "other", Scope: c.scope(connector.Status, testCheck)},
		"other check":  {ParentID: testParent, Scope: c.scope(connector.Status, testOther)},
	} {
		if _, err := c.service.RecordCheckSend(context.Background(), cmd); !errors.Is(err, errUnavailable) || c.state() != before || c.slot().checkScope != armed {
			t.Fatal(name, err, c.state())
		}
	}
	for name, mark := range map[string]func(*Slot[parts], bool){
		"closing":           func(s *Slot[parts], v bool) { s.closing = v },
		"startup uncertain": func(s *Slot[parts], v bool) { s.startupUncertain = v },
	} {
		mark(c.slot(), true)
		_, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)})
		mark(c.slot(), false)
		if !errors.Is(err, errUnavailable) || c.state() != before || c.slot().checkScope != armed {
			t.Fatal(name, err)
		}
	}
	scope := c.scope(connector.Status, testCheck)
	err := c.waits(func() error {
		_, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: scope})
		return err
	})
	if err != nil || c.state() != `parent="parent" expected="11111111-1111-4111-8111-111111111111" ack="" send=true` || len(c.calls.take()) != 0 || c.slot().checkScope != armed {
		t.Fatal(err, c.state())
	}
	slot := c.slot()
	c.service.current = nil
	if _, err = c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: scope}); !errors.Is(err, errUnavailable) {
		t.Fatal("no slot", err)
	}
	c.service.current = slot
}

// B-RECORD-SCOPE: a Send record whose parent and check ID equal the armed
// check's but whose scope differs from the armed scope in exactly one field
// is refused and changes nothing, so a following argument-free status call
// on the slot's own socket acknowledges nothing. The control row records
// the Send of the exact armed scope. Another check ID is pinned by
// TestRecordCheckSendRecordsOnlyTheArmedCheckOfTheBoundParent; another
// mode records nothing.
func TestRecordCheckSendRefusesAScopeOtherThanTheArmedOne(t *testing.T) {
	rows := scopeVariations
	// Every Scope field is varied by a row or excluded in scopeVariations,
	// so a new field fails here until it is classified.
	covered := map[string]bool{"Mode": true, "Model": true, "Challenge": true, "CheckID": true}
	for _, row := range rows {
		covered[row.field] = true
	}
	fields := reflect.TypeFor[connector.Scope]()
	for i := range fields.NumField() {
		if !covered[fields.Field(i).Name] {
			t.Fatal("scope field not varied", fields.Field(i).Name)
		}
	}
	for _, row := range rows {
		t.Run(row.field, func(t *testing.T) {
			c := newCheckHarness(t, true)
			c.arm(testParent, testCheck)
			scope := c.scope(connector.Status, testCheck)
			row.vary(&scope)
			if !connector.ValidScope(scope) || scope == c.scope(connector.Status, testCheck) {
				t.Fatalf("the row does not vary one field of a valid scope: %+v", scope)
			}
			before, armed := c.state(), c.slot().checkScope
			if _, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: scope}); !errors.Is(err, errUnavailable) || c.state() != before || c.slot().checkScope != armed {
				t.Fatal("a Send of another scope was recorded", err, c.state(), c.slot().checkScope)
			}
			if out, err := c.observe(c.slot(), nil); err != nil || out.State.CheckID != nil || c.state() != before || c.slot().checkScope != armed {
				t.Fatal("an argument-free status call acknowledged the check", out, err, c.state())
			}
		})
	}
	t.Run("exact armed scope", func(t *testing.T) {
		c := newCheckHarness(t, true)
		c.arm(testParent, testCheck)
		if _, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)}); err != nil {
			t.Fatal(err)
		}
		if out, err := c.observe(c.slot(), nil); err != nil || out.State.CheckID == nil || *out.State.CheckID != testCheck ||
			c.state() != `parent="parent" expected="11111111-1111-4111-8111-111111111111" ack="11111111-1111-4111-8111-111111111111" send=true` {
			t.Fatal("the armed Send was not recorded", out, err, c.state())
		}
	})
}
