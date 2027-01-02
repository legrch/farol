package read

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func preparation() wire.ChatReadonlyPrepare {
	shown := strings.ReplaceAll(id, "0", "1")
	return wire.ChatReadonlyPrepare{
		OperationId:    id,
		ShownId:        &shown,
		SessionId:      "session",
		TurnId:         "turn",
		WorkspaceId:    "w",
		WorkspaceLabel: "Work",
		RelativePath:   "note.md",
		Publication: wire.ComputerAuthorityPublication{
			Fence:              "1",
			StoreRevision:      "2",
			SettingsRevision:   "3",
			Generation:         "4",
			ApprovalDigest:     strings.Repeat("a", 64),
			PublishOperationId: "publish",
		},
		Facts: wire.ChatTaskFacts{BuildId: "build"},
	}
}

func TestAPreparationIsTakenWhole(t *testing.T) {
	body := preparation()
	shown := *body.ShownId
	owner := &owned{prepared: readsvc.PreparePreviewResult{
		Until:      time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC),
		Bytes:      7,
		Characters: 5,
	}}
	out := call(t, owner, "prepare", "envelope", body)
	var answer wire.ChatReadonlyPrepared
	if err := json.Unmarshal(out.Data, &answer); err != nil || out.Status != "ok" || answer != (wire.ChatReadonlyPrepared{
		ExpiresAt:         "2026-12-23T10:00:00.000Z",
		Bytes:             "7",
		ContextCharacters: 5,
	}) {
		t.Fatal(out, answer, err)
	}
	if string(out.Data) != `{"expiresAt":"2026-12-23T10:00:00.000Z","bytes":"7","contextCharacters":5}` {
		t.Fatal(string(out.Data))
	}
	got := owner.said.(readsvc.PreparePreviewCommand)
	if len(got.Digest) != 64 {
		t.Fatal(got.Digest)
	}
	digest := got.Digest
	got.Digest = ""
	if got != (readsvc.PreparePreviewCommand{
		OperationID: "envelope",
		ID:          id,
		Shown:       shown,
		SessionID:   "session",
		TurnID:      "turn",
		Workspace:   "w",
		Label:       "Work",
		Path:        "note.md",
		Facts:       task.Facts{Build: "build"},
		Publication: read.Publication{
			Fence:              "1",
			StoreRevision:      "2",
			SettingsRevision:   "3",
			Generation:         "4",
			ApprovalDigest:     strings.Repeat("a", 64),
			PublishOperationID: "publish",
		},
	}) {
		t.Fatal(got)
	}
	// The same request has the same digest.
	call(t, owner, "prepare", "envelope", body)
	if got := owner.said.(readsvc.PreparePreviewCommand); got.Digest != digest {
		t.Fatal("digest of the same request")
	}
	// Another request has another digest.
	body.RelativePath, body.ShownId = "other.md", nil
	call(t, owner, "prepare", "envelope", body)
	if got := owner.said.(readsvc.PreparePreviewCommand); got.Digest == digest || got.Shown != "" {
		t.Fatal(got)
	}
}
