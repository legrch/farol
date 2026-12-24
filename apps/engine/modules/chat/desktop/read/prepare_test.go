package read

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAPreparationIsTakenWhole(t *testing.T) {
	shown := strings.ReplaceAll(id, "0", "1")
	owner := &owned{prepared: service.PrepareResult{Until: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC), Bytes: 7, Characters: 5}}
	body := wire.ChatReadonlyPrepare{OperationId: id, ShownId: &shown, SessionId: "session", TurnId: "turn", WorkspaceId: "w", WorkspaceLabel: "Work", RelativePath: "note.md",
		Publication: wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "2", SettingsRevision: "3", Generation: "4", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publish"},
		Facts:       wire.ChatTaskFacts{BuildId: "build"}}
	out := call(t, owner, "prepare", "envelope", body)
	var answer wire.ChatReadonlyPrepared
	if err := json.Unmarshal(out.Data, &answer); err != nil || out.Status != "ok" || answer != (wire.ChatReadonlyPrepared{ExpiresAt: "2026-12-23T10:00:00.000Z", Bytes: "7", ContextCharacters: 5}) {
		t.Fatal(out, answer, err)
	}
	got := owner.said.(service.PrepareCommand)
	if len(got.Digest) != 64 {
		t.Fatal(got.Digest)
	}
	digest := got.Digest
	got.Digest = ""
	if got != (service.PrepareCommand{OperationID: "envelope", ID: id, Shown: shown, SessionID: "session", TurnID: "turn", Workspace: "w", Label: "Work", Path: "note.md", Facts: task.Facts{Build: "build"},
		Publication: peer.ReadPublication{Fence: "1", StoreRevision: "2", SettingsRevision: "3", Generation: "4", ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publish"}}) {
		t.Fatal(got)
	}
	// Another request has another digest.
	body.RelativePath, body.ShownId = "other.md", nil
	call(t, owner, "prepare", "envelope", body)
	if got := owner.said.(service.PrepareCommand); got.Digest == digest || got.Shown != "" {
		t.Fatal(got)
	}
}
