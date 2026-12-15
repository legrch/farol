package session

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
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

func (c *checkHarness) verify(handle SlotHandle, catalogue bool, workspace, call string) (*VerifyResult, error) {
	return c.service.Verify(context.Background(), VerifyCommand{Slot: handle, Catalogue: catalogue, Challenge: "challenge", WorkspaceID: workspace, CallID: call})
}

// A first verification runs every effect under the admission in this order;
// a repeat discloses the retained proof without a new attempt or inspection.
func TestVerifyRunsTheWholeSequenceUnderTheAdmission(t *testing.T) {
	for _, catalogue := range []bool{false, true} {
		c := newCheckHarness(t, false)
		c.slot().opened.Execution.TurnID = "turn-1"
		workspace, begin, recorded := "work", "begin work call held=true", "record work call held=true"
		if catalogue {
			workspace, begin, recorded = "", "begin catalogue call held=true", "record  call held=true"
		}
		var out *VerifyResult
		err := c.waits(func() error {
			var err error
			out, err = c.verify(c.slot(), catalogue, workspace, "call")
			return err
		})
		if err != nil || out.Disclosure != "state of runtime turn-1" {
			t.Fatal(catalogue, out, err)
		}
		requireCalls(t, c.calls.take(), "refresh first held=true", "challenge held=true", "proof held=true", begin,
			fmt.Sprintf("admit first catalogue=%v held=true", catalogue),
			fmt.Sprintf("inspect first turn %s call catalogue=%v turn=turn-1 held=true", workspace, catalogue),
			recorded, "disclose first turn runtime held=true")
		want := port.ConnectorVerification{Host: c.slot().host, Binding: port.TaskBinding{ParticipantID: "participant", TurnID: "turn"},
			ChallengeDigest: sha256.Sum256([]byte("challenge")), WorkspaceID: workspace, CallID: "call", Catalogue: catalogue}
		if *c.owner.proof != want {
			t.Fatalf("recorded %+v", *c.owner.proof)
		}
		if out, err = c.verify(c.slot(), catalogue, workspace, "later"); err != nil || out.Disclosure == nil {
			t.Fatal("repeat", err)
		}
		requireCalls(t, c.calls.take(), "refresh first held=true", "challenge held=true", "proof held=true",
			fmt.Sprintf("admit first catalogue=%v held=true", catalogue), "disclose first turn runtime held=true")
	}
}

func TestVerifyRefusesBeforeAnyEffectOrStopsAtTheFailingStep(t *testing.T) {
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness) SlotHandle
	}{
		{"no slot", func(c *checkHarness) SlotHandle { slot := c.slot(); c.service.current = nil; return slot }},
		{"no handle", func(*checkHarness) SlotHandle { return nil }},
		{"another slot", func(c *checkHarness) SlotHandle { copy := *c.slot(); return &copy }},
		{"closing", func(c *checkHarness) SlotHandle { c.slot().closing = true; return c.slot() }},
		{"startup uncertain", func(c *checkHarness) SlotHandle { c.slot().startupUncertain = true; return c.slot() }},
		{"no verifier", func(c *checkHarness) SlotHandle { c.service.verifier = nil; return c.slot() }},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, false)
			handle := row.prepare(c)
			if out, err := c.verify(handle, false, "work", "call"); !errors.Is(err, errUnavailable) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take())
		})
	}
	failed := errors.New("failed")
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness)
		want    error
		calls   []string
	}{
		{"refresh", func(c *checkHarness) { c.verifier.refreshErr = failed }, failed, []string{"refresh first held=true"}},
		{"no owner", func(c *checkHarness) { c.verifier.owner = nil }, errUnavailable, []string{"refresh first held=true"}},
		{"lease", func(c *checkHarness) { c.verifier.admitErr = failed }, failed,
			[]string{"refresh first held=true", "challenge held=true", "proof held=true", "begin work call held=true", "admit first catalogue=false held=true"}},
		{"inspection", func(c *checkHarness) { c.verifier.inspectErr = failed }, failed,
			[]string{"refresh first held=true", "challenge held=true", "proof held=true", "begin work call held=true", "admit first catalogue=false held=true",
				"inspect first turn work call catalogue=false turn= held=true"}},
		{"disclosure", func(c *checkHarness) { c.verifier.discloseErr = failed }, failed,
			[]string{"refresh first held=true", "challenge held=true", "proof held=true", "begin work call held=true", "admit first catalogue=false held=true",
				"inspect first turn work call catalogue=false turn= held=true", "record work call held=true", "disclose first turn runtime held=true"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, false)
			row.prepare(c)
			if out, err := c.verify(c.slot(), false, "work", "call"); !errors.Is(err, row.want) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
	for name, change := range map[string]func(*VerifyCommand){
		"other kind":      func(cmd *VerifyCommand) { cmd.Catalogue, cmd.WorkspaceID = true, "" },
		"other workspace": func(cmd *VerifyCommand) { cmd.WorkspaceID = "other" },
		"other challenge": func(cmd *VerifyCommand) { cmd.Challenge = "other" },
	} {
		t.Run("previous "+name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			cmd := VerifyCommand{Slot: c.slot(), Challenge: "challenge", WorkspaceID: "work", CallID: "call"}
			change(&cmd)
			if out, err := c.service.Verify(context.Background(), cmd); !errors.Is(err, errUnavailable) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take(), "refresh first held=true", "challenge held=true", "proof held=true",
				fmt.Sprintf("admit first catalogue=%v held=true", cmd.Catalogue))
		})
	}
}

// NF-1512-SCOPE: after Close and Open, the closed slot's verification handle
// is refused before any effect even though the new slot has the same
// binding and execution; the new slot's own handle verifies.
func TestVerifyOfAClosedSlotIsRefusedAfterReopen(t *testing.T) {
	c := newCheckHarness(t, false)
	old := c.slot()
	if _, err := c.close("close", nil); err != nil {
		t.Fatal(err)
	}
	current := c.slot()
	c.calls.take()
	if old.Binding() != current.Binding() || old.Execution() != current.Execution() {
		t.Fatal("the reopened slot differs in binding or execution")
	}
	if out, err := c.verify(old, false, "work", "call"); !errors.Is(err, errUnavailable) || out != nil {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take())
	if out, err := c.verify(current, false, "work", "call"); err != nil || out.Disclosure == nil {
		t.Fatal("the new slot's own verification", err)
	}
}
