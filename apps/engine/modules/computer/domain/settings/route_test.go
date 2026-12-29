package settings

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestTheSavedRouteKeepsTheOrderOfAnObservedTurn(t *testing.T) {
	approved := time.Date(2026, 12, 27, 11, 0, 0, 123456789, time.FixedZone("approval", 3600))
	asked := TaskRoute{ThreadID: "thread", TurnID: "turn", ApprovedAt: approved, ExpiresAt: approved.Add(12 * time.Hour)}
	route := asked.Document()
	text := string(document.Compact(route))
	const want = `{"transport":"","socketPath":"","expectedCodexHome":"","workspaceId":"","projectId":"","observeThreadId":"thread","observeTurnId":"turn",` +
		`"projectRoot":"","projectIdentity":{"device":"","inode":""},"writerIdentity":{"device":"","inode":""},"gitCommonDirectory":"",` +
		`"execution":{"sandbox":"","approvalPolicy":""},"harness":"codex","computerGeneration":0,"hostGeneration":0,` +
		`"approvedAt":"2026-12-27T10:00:00.123Z","expiresAt":1798408800123}`
	if text != want {
		t.Error(text)
	}
}
