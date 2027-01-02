package consent

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestConversationsKeepTheirOwnCapture(t *testing.T) {
	trace := []string{}
	m := &models{trace: &trace}
	shared := New(m)
	account := &capabilityport.ApprovedAccount{
		Grant: grant{
			trace:    &trace,
			approval: approved,
		},
		ApprovalID: "approval",
	}
	clocks := map[string]*clock{
		"first":  {now: 1},
		"second": {now: 2},
	}
	captured := map[string]capabilityport.CapturedModel{}
	for _, name := range []string{"first", "second"} {
		model, err := shared.Capture(context.Background(), capabilityport.CaptureModelParams{
			Account:     account,
			Capture:     selection.Capture{Selection: selection.Selection{ModelID: name}},
			Observation: observation,
			Clock:       clocks[name],
		})
		if err != nil {
			t.Fatal(name, err)
		}
		captured[name] = model
	}
	// Both are bound only after both captures, so a capture the capability had
	// kept could not serve both.
	guards := map[string]capabilityport.SendGuard{}
	for name, model := range captured {
		guard, err := shared.Bind(capabilityport.BindParams{
			Account:  account,
			Original: original,
			Selected: "principal",
			Model:    model,
		})
		if err != nil {
			t.Fatal(name, err)
		}
		guards[name] = guard
	}
	for _, name := range []string{"first", "second", "first"} {
		m.rechecked = nil
		if err := guards[name].Authorize(context.Background(), current{
			trace: &trace,
			live:  original,
		}); err != nil || len(m.rechecked) != 1 || m.rechecked[0] != name || m.recheckAt != clocks[name].now {
			t.Fatal("a conversation used another capture", name, err, m.rechecked, m.recheckAt)
		}
	}
}
