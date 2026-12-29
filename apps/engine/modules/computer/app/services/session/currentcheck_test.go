package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func (d *digesterDouble) ProofDigest(proof connector.ConnectorVerification) (string, error) {
	return d.of(proof)
}

func TestCurrentCheckObservesTheSlotThenTheStoreThenTheProofUnderTheAdmission(t *testing.T) {
	for _, proven := range []bool{false, true} {
		c := newCheckHarness(t, proven)
		var out *CurrentCheckResult
		err := c.waits(func() error {
			var err error
			out, err = c.service.CurrentCheck(context.Background(), CurrentCheckQuery{})
			return err
		})
		want := CurrentCheckResult{Binding: c.binding, ComputerGeneration: "3", ChallengeDigest: digestOf("challenge")}
		if proven {
			want.ProofCurrent, want.ProofDigest, want.ProofWorkspaceID = true, c.proofDigest(), "work"
		}
		if err != nil || *out != want {
			t.Fatal(proven, out, err)
		}
		requireCalls(t, c.calls.take(), "refresh first held=true", "store held=true", "proof held=true")
	}
	// A verification that was begun and gave no proof is told, not refused.
	pending := newCheckHarness(t, false)
	pending.owner.err = authority.Fail(authority.VerificationUnconfirmed, "connector-owner")
	if out, err := pending.service.CurrentCheck(context.Background(), CurrentCheckQuery{}); err != nil ||
		*out != (CurrentCheckResult{Binding: pending.binding, ComputerGeneration: "3", ChallengeDigest: digestOf("challenge"), ProofUnconfirmed: true}) {
		t.Fatal(out, err)
	}
	owner, expired := errors.New("proof"), authority.Fail("AUTHORITY_EXPIRED", "connector-owner")
	for _, row := range []struct {
		name    string
		prepare func(*checkHarness)
		want    error
		calls   []string
	}{
		{"no slot", func(c *checkHarness) { c.service.current = nil }, errUnavailable, nil},
		{"closing", func(c *checkHarness) { c.slot().closing = true }, errUnavailable, nil},
		{"startup uncertain", func(c *checkHarness) { c.slot().startupUncertain = true }, errUnavailable, nil},
		{"no owner", func(c *checkHarness) { c.verifier.owner = nil }, errUnavailable, nil},
		{"no verifier", func(c *checkHarness) { c.service.verifier = nil }, errUnavailable, nil},
		{"no challenge", func(c *checkHarness) { c.slot().challengeDigest = "" }, errUnavailable, nil},
		{"no runtime", func(c *checkHarness) { c.slot().opened.Endpoint.Binding.RuntimeID = "" }, errUnavailable, nil},
		{"store failure", func(c *checkHarness) { c.store.err = errors.New("store") }, errUnavailable, []string{"refresh first held=true", "store held=true"}},
		{"approval absent", func(c *checkHarness) { c.store.absent = true }, errUnavailable, []string{"refresh first held=true", "store held=true"}},
		{"no store", func(c *checkHarness) { c.service.checks = nil }, errUnavailable, []string{"refresh first held=true"}},
		{"approval not renewed", func(c *checkHarness) { c.verifier.refreshErr = expired }, expired, []string{"refresh first held=true"}},
		{"approval expired", func(c *checkHarness) { c.owner.err = expired }, expired, []string{"refresh first held=true", "store held=true", "proof held=true"}},
		{"owner failure is unmapped", func(c *checkHarness) { c.owner.err = owner }, owner, []string{"refresh first held=true", "store held=true", "proof held=true"}},
		{"proof of another challenge", func(c *checkHarness) { c.owner.proof.ChallengeDigest = [32]byte{1} }, errUnavailable, []string{"refresh first held=true", "store held=true", "proof held=true"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			row.prepare(c)
			out, err := c.service.CurrentCheck(context.Background(), CurrentCheckQuery{})
			if !errors.Is(err, row.want) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
}

// A proof that cannot be named by a digest is reported by no check.
func TestCurrentCheckRefusesAProofWithoutADigest(t *testing.T) {
	c := newCheckHarness(t, true)
	c.digests.err = errors.New("digest")
	if out, err := c.service.CurrentCheck(context.Background(), CurrentCheckQuery{}); err == nil || out != nil {
		t.Fatal("observed a proof without its digest", out)
	}
}
