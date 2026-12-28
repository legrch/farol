package session

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The state carries the receipt of the current proof and its digest, and is
// disclosed through the lease once.
func TestTheStateDisclosesTheCurrentProofThroughTheLease(t *testing.T) {
	digest, call := sha256.Sum256([]byte("challenge")), digestOf("call")
	for _, test := range []struct {
		name  string
		proof *capability.ConnectorVerification
		check func(*checkHarness, connector.VerificationState) bool
	}{
		{"no proof", nil, func(_ *checkHarness, s connector.VerificationState) bool {
			return s.Receipt == nil && s.CatalogueReceipt == nil && s.ReceiptSHA256 == nil
		}},
		{"workspace", &capability.ConnectorVerification{ChallengeDigest: digest, WorkspaceID: "work", CallID: "call", EntryCount: 2, Truncated: true}, func(c *checkHarness, s connector.VerificationState) bool {
			want := connector.VerificationReceipt{Binding: c.binding, Execution: checkExecution, ChallengeSHA256: hex.EncodeToString(digest[:]),
				WorkspaceID: "work", CallIDSHA256: call, EntryCount: 2, Truncated: true}
			sum, _ := c.digests.ReceiptDigest(want)
			return s.Receipt != nil && *s.Receipt == want && s.CatalogueReceipt == nil && s.ReceiptSHA256 != nil && *s.ReceiptSHA256 == sum
		}},
		{"catalogue", &capability.ConnectorVerification{ChallengeDigest: digest, CallID: "call", Catalogue: true}, func(c *checkHarness, s connector.VerificationState) bool {
			want := connector.CatalogueReceipt{Binding: c.binding, Execution: checkExecution, ChallengeSHA256: hex.EncodeToString(digest[:]), CallIDSHA256: call}
			sum, _ := c.digests.CatalogueReceiptDigest(want)
			return s.CatalogueReceipt != nil && *s.CatalogueReceipt == want && s.Receipt == nil && s.ReceiptSHA256 != nil && *s.ReceiptSHA256 == sum
		}},
	} {
		c := newCheckHarness(t, false)
		c.owner.proof = test.proof
		out, err := c.observe(nil, nil)
		if err != nil || out.State.Binding != c.binding || out.State.CheckID != nil || !test.check(c, out.State) {
			t.Fatalf("%s: %+v, %v", test.name, out, err)
		}
		requireCalls(t, c.calls.take(), "admit first catalogue=true held=true", "proof held=true", "disclose first participant held=true")
	}
}

// A proof with no receipt of its own, a receipt out of its limits and a digest
// that failed are the service's refusal before the lease is read; the refusals
// of the owner and of the lease are kept.
func TestAStateThatHasNoReceiptIsRefused(t *testing.T) {
	failed := errors.New("failed")
	const disclosed = "disclose first participant held=true"
	for _, test := range []struct {
		name  string
		set   func(*checkHarness)
		want  error
		asked bool
	}{
		{"a catalogue proof names a workspace", func(c *checkHarness) { c.owner.proof.Catalogue = true }, errUnavailable, false},
		{"a catalogue proof counts entries", func(c *checkHarness) {
			c.owner.proof.Catalogue, c.owner.proof.WorkspaceID, c.owner.proof.EntryCount = true, "", 1
		}, errUnavailable, false},
		{"a catalogue proof is truncated", func(c *checkHarness) {
			c.owner.proof.Catalogue, c.owner.proof.WorkspaceID, c.owner.proof.Truncated = true, "", true
		}, errUnavailable, false},
		{"the workspace is no identifier", func(c *checkHarness) { c.owner.proof.WorkspaceID = "a b" }, errUnavailable, false},
		{"the digest failed", func(c *checkHarness) { c.digests.err = failed }, errUnavailable, false},
		{"the digest is none", func(c *checkHarness) { c.service.digests = constantDigest("none") }, errUnavailable, true},
		{"no owner", func(c *checkHarness) { c.verifier.owner = nil }, errUnavailable, false},
		{"the owner failed", func(c *checkHarness) { c.owner.err = failed }, failed, false},
		{"the lease refused", func(c *checkHarness) { c.verifier.discloseErr = failed }, failed, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			test.set(c)
			if out, err := c.observe(nil, nil); out != nil || !errors.Is(err, test.want) {
				t.Fatal(out, err)
			}
			if asked := slices.Contains(c.calls.take(), disclosed); asked != test.asked {
				t.Fatal("the lease was read:", asked)
			}
		})
	}
}

// constantDigest answers every digest with one text.
type constantDigest string

func (d constantDigest) ReceiptDigest(connector.VerificationReceipt) (string, error) {
	return string(d), nil
}
func (d constantDigest) CatalogueReceiptDigest(connector.CatalogueReceipt) (string, error) {
	return string(d), nil
}
func (d constantDigest) ProofDigest(capability.ConnectorVerification) (string, error) {
	return string(d), nil
}
