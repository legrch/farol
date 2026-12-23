package connector

import (
	"encoding/json"
	"testing"
)

func TestDeltaWritesAClearedFieldAsNullAndOmitsTheRest(t *testing.T) {
	tunnel := "tunnel-1"
	before := Settings{Revision: 4, Connector: Connector{Generation: 2, TunnelID: &tunnel}}
	after := before
	after.Connector.TunnelID = nil
	data, err := json.Marshal(diff(before, after))
	if err != nil || string(data) != `{"connector":{"tunnelId":null}}` {
		t.Fatalf("%s %v", data, err)
	}
	if !diff(before, before).Unchanged() {
		t.Fatal("equal settings changed")
	}
	// Equal values behind different pointers are not a change.
	same := "tunnel-1"
	after.Connector.TunnelID = &same
	if !diff(before, after).Unchanged() {
		t.Fatal("an equal tunnel changed")
	}
}

func TestSameReadsValuesThroughEveryPointer(t *testing.T) {
	folder, again, other, action := "a", "a", "b", "act"
	readiness := func(workspace, needs *string) Readiness {
		return Readiness{Verified: &Verification{WorkspaceID: workspace}, NeedsAction: needs}
	}
	if !sameReadiness(readiness(&folder, &action), readiness(&again, &action)) ||
		sameReadiness(readiness(&folder, &action), readiness(&other, &action)) ||
		sameReadiness(readiness(&folder, &action), readiness(&folder, nil)) ||
		sameReadiness(readiness(&folder, nil), Readiness{}) {
		t.Fatal("readiness is compared by value")
	}
	attachment := func(workspace *string, receipt string) *Attachment {
		return &Attachment{AttachmentProof: AttachmentProof{WorkspaceID: workspace, ReceiptSHA256: receipt}}
	}
	if !sameAttachment(attachment(&folder, "r"), attachment(&again, "r")) ||
		sameAttachment(attachment(&folder, "r"), attachment(&other, "r")) ||
		sameAttachment(attachment(&folder, "r"), attachment(&folder, "s")) ||
		sameAttachment(attachment(nil, "r"), nil) {
		t.Fatal("an attachment is compared by value")
	}
}
