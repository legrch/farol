package settings

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestSetupProgress(t *testing.T) {
	d := rich(t).With("setup.chatgpt.visited", false)
	general := document.New(kv("openAtLaunch", "computer"), kv("sidebarDefault", "rail"), kv("activityDetail", "technical"))
	if made(t, General(general), d).Text("general.sidebarDefault") != "rail" {
		t.Fatal("general")
	}
	if !made(t, Visit("chatgpt"), d).Flag("setup.chatgpt.visited") {
		t.Fatal("visit")
	}
	done := made(t, Journey("chatgpt", true), d)
	if !done.Flag("setup.journey.dismissed") || !done.Flag("setup.chatgpt.visited") || Completing(done, true) || !Completing(d, true) || Completing(d, false) {
		t.Fatal("journey")
	}
	if !made(t, Journey("verify", false), done).Flag("setup.journey.dismissed") {
		t.Fatal("a finished setup was revoked")
	}
	for _, change := range []Change{Visit("x"), Journey("x", false)} {
		if _, err := change(d); !errors.Is(err, domain.ErrSettingsInput) {
			t.Fatal(err)
		}
	}
}

func TestOnlyAnEditOfTheHistoricalJournalIsCleared(t *testing.T) {
	d := rich(t)
	pending := object(t, `{"operationId":"o","workspaceId":"w","relativePath":"a","computerGeneration":1,"submittedAt":"2026-10-04T09:00:00Z"}`)
	held := d.With("computer.pendingEdit", pending)
	if !Historical(held, "o") || Historical(held, "p") || Historical(d, "o") ||
		Historical(d.With("computer.pendingEdit", pending.With("backend", delivery.Backend)), "o") {
		t.Fatal("historical")
	}
	if next, err := ClearEdit(held); err != nil || next.Get("computer.pendingEdit") != nil || next.Count("revision") != 11 {
		t.Fatal(err)
	}
}
