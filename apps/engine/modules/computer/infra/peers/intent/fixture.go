package intent

import (
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// Fixture is a test seam over one account of this package for the composition
// tests that replace or revoke its grant. Production code never constructs it.
type Fixture struct{ a *account }

// FixtureOf returns the test seam of one account this package opened.
func FixtureOf(a peer.IntentAccount) Fixture {
	out, _ := a.(*account)
	return Fixture{a: out}
}

// Install replaces the approval owner, grant and selected approval, as an
// approval does. The Send scope stays the preview's own.
func (f Fixture) Install(owner *conversation.Account, grant *conversation.AccountGrant, approvalID string) {
	f.a.owner, f.a.grant, f.a.approvalID = owner, grant, approvalID
}

// Select changes the selected approval ID.
func (f Fixture) Select(approvalID string) { f.a.approvalID = approvalID }

// Drop removes the private grant.
func (f Fixture) Drop() { f.a.grant = nil }
