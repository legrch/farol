package session

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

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
		if err != nil || out.State.Binding != c.binding || out.State.Receipt == nil && out.State.CatalogueReceipt == nil || disclosedTurn(out.State) != "turn-1" {
			t.Fatal(catalogue, out, err)
		}
		requireCalls(t, c.calls.take(), "refresh first held=true", "challenge held=true", "proof held=true", begin,
			fmt.Sprintf("admit first catalogue=%v held=true", catalogue),
			fmt.Sprintf("inspect first turn %s call catalogue=%v turn=turn-1 held=true", workspace, catalogue),
			recorded, "proof held=true", "disclose first participant held=true")
		want := connector.ConnectorVerification{Host: c.slot().host, Binding: authority.Binding{ParticipantID: "participant", TurnID: "turn"},
			ChallengeDigest: sha256.Sum256([]byte("challenge")), WorkspaceID: workspace, CallID: "call", Catalogue: catalogue}
		if *c.owner.proof != want {
			t.Fatalf("recorded %+v", *c.owner.proof)
		}
		if out, err = c.verify(c.slot(), catalogue, workspace, "later"); err != nil || out.State.ReceiptSHA256 == nil {
			t.Fatal("repeat", err)
		}
		requireCalls(t, c.calls.take(), "refresh first held=true", "challenge held=true", "proof held=true",
			fmt.Sprintf("admit first catalogue=%v held=true", catalogue), "proof held=true", "disclose first participant held=true")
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
				"inspect first turn work call catalogue=false turn=turn held=true"}},
		{"disclosure", func(c *checkHarness) { c.verifier.discloseErr = failed }, failed,
			[]string{"refresh first held=true", "challenge held=true", "proof held=true", "begin work call held=true", "admit first catalogue=false held=true",
				"inspect first turn work call catalogue=false turn=turn held=true", "record work call held=true", "proof held=true", "disclose first participant held=true"}},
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
	if out, err := c.verify(current, false, "work", "call"); err != nil || out.State.ReceiptSHA256 == nil {
		t.Fatal("the new slot's own verification", err)
	}
}
