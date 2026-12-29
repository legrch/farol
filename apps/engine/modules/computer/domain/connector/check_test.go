package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"testing"
)

func testDigest(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}

func testRequest(n int) Request {
	return Request{OperationID: fmt.Sprintf("00000000-0000-4000-8000-%012d", n), Fingerprint: testDigest("caller"), ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
}

func testScope(mode check.Mode) check.Scope {
	s := check.Scope{Mode: mode, ScopeDigest: testDigest("scope"), BuildID: testDigest("build"), BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "1", ComputerGeneration: "1", TunnelID: "tunnel", AppName: "Farol Dev", WorkspaceID: "workspace", ChallengeDigest: testDigest("challenge"), Model: "temporary-instant", DocumentDigest: testDigest("document")}
	if mode == check.Status {
		s.CheckID = "49a0cb44-5c67-4aae-9b56-41db024507d3"
		s.AttachmentDigest = testDigest("proof")
	} else {
		s.Challenge = "challenge"
	}
	s.PromptDigest = testDigest(check.Prompt(s))
	return s
}

func TestOriginalIdentityAndChangedInputNeverBecomeFresh(t *testing.T) {
	j, e := preparedJournal(t, check.Status)
	again, first, err := j.Begin(e.Request)
	if err != nil || first || len(again.Entries) != 1 {
		t.Fatal("duplicate was not original observation", err)
	}
	changed := e.Request
	changed.Fingerprint = testDigest("changed caller")
	if _, _, err := j.Begin(changed); !errors.Is(err, ErrRefused) {
		t.Fatal("changed input accepted", err)
	}
	// A new owner click supersedes the unsettled earlier attempt: it is kept
	// as unknown (it was prepared), never re-sent and never verified.
	next, first, err := j.Begin(testRequest(2))
	if err != nil || !first {
		t.Fatal("repeated owner check was blocked", err)
	}
	if prior, _ := next.Find(e.Request.OperationID); prior.Phase != OutcomeUnknown || prior.Scope == nil {
		t.Fatal("superseded attempt was not retained as unknown", prior.Phase)
	}
	if _, err := next.Advance(e.Request.OperationID, e); err == nil {
		t.Fatal("superseded attempt advanced again")
	}
	copy, _ := j.Find(e.Request.OperationID)
	copy.Scope.AppName = "different"
	if original, _ := j.Find(e.Request.OperationID); original.Scope.AppName != "Farol Dev" {
		t.Fatal("observation mutated stored scope")
	}
}
