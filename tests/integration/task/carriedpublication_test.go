package task_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	settingsdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/settings"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peer/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The digest of the approval and what the publication keeps for Task of a full
// source, with its read, follow-up, controls and effort, stay byte for byte what
// they were when the desktop's wire carried them.
func TestPublicationKeepsItsBytesForAFullSource(t *testing.T) {
	p, facts := currentSourcePublicationFixture(t)
	proof := func(kind, schema string) *wire.TaskSourceControl {
		return &wire.TaskSourceControl{Kind: kind, Protocol: "codex-app-server/v2", BaseSchemaSha256: strings.Repeat("c", 64), SchemaSha256: strings.Repeat(schema, 64)}
	}
	facts.Controls = &wire.TaskSourceControls{ExecutableSha256: strings.Repeat("a", 64),
		Message: proof("codex-message-schema/v1", "8"), Interrupt: proof("codex-interrupt-schema/v1", "9"), MessageLacking: new(true)}
	request := sourcePublicationRequest(t, p, facts)
	approval, err := settingsdesktop.ParseApproval(p.approval, "owner", "computer")
	if err != nil {
		t.Fatal(err)
	}
	published, err := p.ingress.publisher().Approved(context.Background(), "full-publish", approval, request)
	if err != nil {
		t.Fatal(err)
	}
	carried := publicationpeer.Selected(p.ingress.known().Carried())
	got, err := json.MarshalIndent(map[string]any{"approvalDigest": published.ApprovalDigest, "codex": carried.Codex, "read": carried.Read}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("WRITE_GOLDEN") != "" {
		if err := os.WriteFile("testdata/task-publication-carried.json", append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/task-publication-carried.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(got)+"\n" != string(want) {
		t.Fatalf("changed bytes:\n%s", got)
	}
}
