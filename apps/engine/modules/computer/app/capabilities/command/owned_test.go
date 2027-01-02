package command

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func ownerAttempt(h *harness) *Attempt {
	p := staged{
		Origin:  commandfixture.Scope(),
		Service: h.owned.S,
	}.Attempt()
	p.client = p.execution.Origin.Host.Client
	p.full, p.handle, p.shown, p.folder, p.startedAt = true, "child", "pwd", "/here", 42
	return p
}

func TestOwnedVisibilityAndState(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Attempt)
		want   process.OwnedState
		can    bool
	}{
		"live":              {func(*Attempt) {}, process.OwnedRunning, true},
		"closed slot":       {func(p *Attempt) { p.owner = nil; p.execution.Origin.ConnectionID = "other" }, process.OwnedRunning, true},
		"stopping":          {func(p *Attempt) { p.cancelling, p.cancelUnknown = true, true }, process.OwnedStopping, false},
		"lost":              {func(p *Attempt) { p.cancelUnknown = true }, process.OwnedUnknown, false},
		"collection failed": {func(p *Attempt) { p.collectionErr = uncertain() }, process.OwnedUnknown, false},
		"requested":         {func(p *Attempt) { p.stopRequested = true }, process.OwnedRequested, false},
		"capture":           {func(p *Attempt) { p.capturing = true }, process.OwnedRunning, false},
		"attempted":         {func(p *Attempt) { p.execution.Attempted = true }, process.OwnedRunning, false},
		"released": {func(p *Attempt) {
			p.execution.Result = &process.Completion{}
			p.execution.Publication = "published"
			p.service = nil
			p.released = &released{}
		}, process.OwnedExited, false},
		"cleaned": {func(p *Attempt) {
			p.execution.Result = &process.Completion{}
			p.execution.Result.Observation.GroupCleanup = process.CleanupConfirmed
			p.execution.Publication = "published"
		}, "", false},
		"foreign owner":    {func(p *Attempt) { p.execution.Origin.OwnerID = "other" }, "", false},
		"foreign computer": {func(p *Attempt) { p.execution.Origin.ComputerID = "other" }, "", false},
		"foreign profile":  {func(p *Attempt) { p.execution.Origin.Host.ProfileID = "other" }, "", false},
		"workspace":        {func(p *Attempt) { p.full = false }, "", false},
		"earlier":          {func(p *Attempt) { p.earlier = true }, "", false},
		"no service":       {func(p *Attempt) { p.service = nil }, "", false},
		"pending":          {func(*Attempt) {}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			p := ownerAttempt(h)
			tc.change(p)
			h.stage("operation", p, false)
			h.l.Records["operation"].Pending = name == "pending"
			rows, err := h.capability().Owned()
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(rows) != 0 {
					t.Fatal("ineligible command listed")
				}
				return
			}
			want := process.OwnedCommand{
				Client:      identity.ChatGPT,
				OperationID: "operation",
				Text:        "pwd",
				Folder:      "/here",
				StartedAt:   42,
				State:       tc.want,
				CanStop:     tc.can,
			}
			if len(rows) != 1 || rows[0] != want {
				t.Fatal(rows)
			}
		})
	}
}

func TestOwnedDistinguishesMissingAndUnreadableLedger(t *testing.T) {
	if rows, err := New(Deps{}).Owned(); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	_, err := rootOver(newHarness(t), &rootRecords{}).Owned()
	commandfixture.Unknown(t, err)
}

func TestLocalOwnerKeepsRestrictedChildrenAfterWithdrawal(t *testing.T) {
	h := newHarness(t)
	p := ownerAttempt(h)
	p.full = false
	p.client = identity.ClaudeLocal
	p.execution.Origin.Host.Client = p.client
	p.owner = nil
	h.stage("local", p, true)
	h.l.State.DrainingClaudeLocal = true
	view := h.capability()
	rows, err := view.Owned()
	if err != nil || len(rows) != 1 || rows[0].Client != identity.ClaudeLocal || !rows[0].CanStop {
		t.Fatal(rows, err)
	}
	p.execution.Origin.Host.Client = identity.ChatGPT
	if rows, err = view.Owned(); err != nil || len(rows) != 0 {
		t.Fatal("untrusted origin", rows, err)
	}
}
