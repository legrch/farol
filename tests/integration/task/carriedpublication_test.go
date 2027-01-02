package task_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
)

// The digest of the approval and what the publication keeps for Task of a full
// source, with its follow-up, controls and effort, stay byte for byte what
// they were when the desktop's wire carried them.
func TestPublicationKeepsItsBytesForAFullSource(t *testing.T) {
	p, facts := currentSourcePublicationFixture(t)
	proof := func(kind, schema string) *settings.Control {
		return &settings.Control{
			Kind:             kind,
			Protocol:         "codex-app-server/v2",
			BaseSchemaSHA256: strings.Repeat("c", 64),
			SchemaSHA256:     strings.Repeat(schema, 64),
		}
	}
	facts.Controls = &settings.Controls{
		ExecutableSHA256: strings.Repeat("a", 64),
		Message:          proof("codex-message-schema/v1", "8"),
		Interrupt:        proof("codex-interrupt-schema/v1", "9"),
		MessageLacking:   true,
	}
	request := sourcePublicationRequest(t, p, facts)
	published, err := p.ingress.Publish(context.Background(), "full-publish", request)
	if err != nil {
		t.Fatal(err)
	}
	carried := publicationpeer.Selected(p.ingress.known().Carried())
	got, err := json.MarshalIndent(map[string]any{
		"approvalDigest": published.ApprovalDigest,
		"codex":          carried.Codex,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/task-publication-carried.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(got)+"\n" != string(want) {
		t.Fatalf("changed bytes:\n%s", got)
	}
}
