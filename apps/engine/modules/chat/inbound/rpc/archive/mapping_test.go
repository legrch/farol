package archive

import (
	"encoding/json"
	"os"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestArchiveWireRejectsPromotedProofsInBothResponseShapes(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../api/desktop/v1/fixtures/chat-archive.json")
	if err != nil || wire.Validate("ChatArchiveReply", raw) != nil {
		t.Fatal("invalid synthetic archive fixture", err)
	}
	for _, kind := range []string{"provenance", "outcome", "ack", "complete", "owner"} {
		var value map[string]any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		switch kind {
		case "provenance":
			value["observation"] = "completed"
		case "outcome":
			value["summary"].(map[string]any)["recordedOutcome"] = "accepted"
		case "ack":
			value["acknowledged"] = true
		case "complete":
			value["complete"] = true
		case "owner":
			value["ownerId"] = "other"
		}
		changed, err := json.Marshal(value)
		if err != nil || wire.Validate("ChatArchiveReply", changed) == nil {
			t.Fatal("promoted archive proof accepted", kind, err)
		}
	}
	if wire.Validate("ChatHistoryResult", raw) == nil {
		t.Fatal("archive DTO became accepted historical result")
	}
}
