package computerroot_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Aggregate in-memory owners and endpoint, not native or live-provider evidence.
func emptyVerificationOpen(t *testing.T) (*computerConnector, *connectorJournalFixture, *settingsNativeFixture, *connectorEndpointFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	s, journal, native, endpoint, input := newConnectorFixture(t)
	a := journal.approval.Clone()
	a.Workspaces, a.Capabilities = nil, nil
	journal.approval = a
	journal.PutApproval(a)
	s.root.known().Approval = a.Clone()
	digest := sha256.Sum256([]byte("visible-challenge"))
	challenge := hex.EncodeToString(digest[:])
	input.ChallengeSha256 = &challenge
	opened, err := s.Open(context.Background(), "open-empty", input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown() })
	return s, journal, native, endpoint, opened
}
