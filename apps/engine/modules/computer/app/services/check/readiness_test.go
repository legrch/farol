package check_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	checksvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorcheck "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// workDocument is a connector that was not verified yet, over the one verified
// folder "work". #C stands for the digest of the challenge it was started with.
const workDocument = `{"revision":7,
"computer":{"generation":1,"workspaces":[{"workspaceId":"work"}]},
"connectors":{"secureMcp":{"generation":1,"profile":"farol","tunnelId":"tunnel","tunnelClient":{"protocol":"p"},"credential":"stored",
 "chatgptApp":{"name":"app","tunnelId":"tunnel","connectorGeneration":1},
 "runtime":{"state":"ready","runtimeGeneration":"live","computerGeneration":1,"buildId":"build","connectorGeneration":1,"observedAt":"t"},
 "challenge":{"value":"v","challengeSha256":"#C","runtimeGeneration":"live","computerGeneration":1,"buildId":"build","preparedAt":"t"},
 "attachment":null,"lastVerifiedAttachment":null}},
"setup":{"computer":{"verified":{"configRevision":1,"workspaceId":"work"}},
 "connect":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false}}}`

// readyDouble is the settings, the process and the claims a check asks. claimed is
// the digest of the one consumed challenge.
type readyDouble struct {
	document             *document.Object
	running, unconfirmed bool
	claimed              string
	unclaimable          error
	// fence is what the launch concluded; nil concludes nothing.
	fence *check.FenceRecovery
}

func (d *readyDouble) Current(context.Context) *document.Object { return d.document }
func (d *readyDouble) Serving(context.Context) bool             { return d.running }
func (d *readyDouble) Unconfirmed(context.Context) bool         { return d.unconfirmed }
func (d *readyDouble) Fence() *check.FenceRecovery              { return d.fence }
func (d *readyDouble) Claimed(challenge string) (bool, error) {
	return d.claimed == challenge, d.unclaimable
}

// judging is holding over a connector that can carry a check and holds no proof.
func judging(t *testing.T) (*checksvc.Owner, *checkStoreDouble, *checkNativeDouble, *slotDouble, *readyDouble) {
	t.Helper()
	store, native, slot, ready, attachments := fixtures(t)
	native.binding.ProofCurrent, native.binding.ProofDigest, native.binding.ProofWorkspaceID = false, "", ""
	return configured(t, dependencies(store, native, slot, ready, attachments)), store, native, slot, ready
}

func running(t *testing.T) *readyDouble {
	t.Helper()
	value, err := document.Decode([]byte(strings.ReplaceAll(workDocument, "#C", checkDigest)))
	if err != nil {
		t.Fatal(err)
	}
	object, _ := value.(*document.Object)
	return &readyDouble{document: object, running: true, fence: &check.FenceRecovery{Status: "reconciled"}}
}

// A refused check leaves nothing: no attempt, no hold and the settings as they
// were. So the same click may begin later.
func TestACheckThatMayNotBeginStoresNothing(t *testing.T) {
	const secure = "connectors.secureMcp."
	for name, row := range map[string]struct {
		change func(*readyDouble, *checkNativeDouble)
		want   error
	}{
		"settings that cannot be shown": {func(d *readyDouble, _ *checkNativeDouble) { d.document = nil }, check.CheckUnreadable},
		"settings that cannot be read": {func(d *readyDouble, _ *checkNativeDouble) {
			d.document = d.document.With("computer.generation", "none")
		}, check.CheckUnreadable},
		"an unknown setup step": {func(d *readyDouble, _ *checkNativeDouble) {
			d.document = d.document.With("setup.connect.outcomeUnknown", true)
		}, check.CheckUnresolved},
		"an unconfirmed process": {func(d *readyDouble, _ *checkNativeDouble) { d.unconfirmed, d.running = true, false }, check.CheckUnresolved},
		"no tunnel": {func(d *readyDouble, _ *checkNativeDouble) {
			d.document = d.document.With(secure+"tunnelId", nil)
		}, check.CheckNotSetUp},
		"a stopped client": {func(d *readyDouble, _ *checkNativeDouble) { d.running = false }, check.CheckNotRunning},
		"another build": {func(d *readyDouble, _ *checkNativeDouble) {
			d.document = d.document.With(secure+"runtime.buildId", "other")
		}, check.CheckNotRunning},
		"no app": {func(d *readyDouble, _ *checkNativeDouble) {
			d.document = d.document.With(secure+"chatgptApp", nil)
		}, check.CheckAppRequired},
		"a proof over another folder": {func(_ *readyDouble, n *checkNativeDouble) {
			n.binding.ProofCurrent, n.binding.ProofWorkspaceID = true, "other"
		}, check.CheckOwnerChanged},
		"a proof over no folder":                    {func(_ *readyDouble, n *checkNativeDouble) { n.binding.ProofCurrent = true }, check.CheckOwnerChanged},
		"a connector that cannot say what it holds": {func(_ *readyDouble, n *checkNativeDouble) { n.silent = check.ErrUnknown }, check.CheckUnreadable},
		"a verification that gave no proof":         {func(_ *readyDouble, n *checkNativeDouble) { n.binding.ProofUnconfirmed = true }, check.CheckChallengeUsed},
		"a challenge that was claimed":              {func(d *readyDouble, _ *checkNativeDouble) { d.claimed = checkDigest }, check.CheckChallengeUsed},
		"claims that cannot be read":                {func(d *readyDouble, _ *checkNativeDouble) { d.unclaimable = errors.New("unsafe") }, check.CheckUnreadable},
		"no challenge and no proof": {func(d *readyDouble, _ *checkNativeDouble) {
			d.document = d.document.With(secure+"challenge", nil)
		}, check.CheckChallengeUsed},
		"a challenge made after the start": {func(d *readyDouble, _ *checkNativeDouble) {
			d.document = d.document.With(secure+"challenge.challengeSha256", strings.Repeat("e", 64))
		}, check.CheckChallengeUsed},
	} {
		t.Run(name, func(t *testing.T) {
			owner, store, native, slot, ready := judging(t)
			usual, proofless := *ready, *native
			row.change(ready, native)
			asked := ready.document
			if _, first, err := owner.Claim(ctx, checkID, checkDigest); !errors.Is(err, row.want) || first {
				t.Fatal(first, err)
			}
			if len(store.journal.Entries) != 0 || slot.count() != 0 || ready.document != asked {
				t.Fatal("it left something", store.journal.Entries, slot.count())
			}
			*ready, *native = usual, proofless
			if _, first, err := owner.Claim(ctx, checkID, checkDigest); err != nil || !first || slot.count() != 1 {
				t.Fatal("the same click began nothing", first, err, slot.count())
			}
		})
	}
}

// A known attempt is read again, whatever holds today, and changes nothing.
func TestAKnownAttemptIsNotJudgedAgain(t *testing.T) {
	owner, store, _, _, ready := judging(t)
	taken(t, owner, claiming)
	ready.document, ready.running, ready.unconfirmed = nil, false, true
	if entry, first, err := owner.Claim(ctx, checkID, checkDigest); err != nil || first || entry.Phase != check.Claimed {
		t.Fatal(entry.Phase, first, err)
	}
	// The identity is still judged by the journal.
	if _, _, err := owner.Claim(ctx, checkID, strings.Repeat("f", 64)); err == nil || errors.Is(err, check.CheckUnreadable) {
		t.Fatal(err)
	}
	if len(store.journal.Entries) != 1 {
		t.Fatal(store.journal.Entries)
	}
}

// A proof is asked for again by a status call, which needs no challenge: no claim
// of it is asked for.
func TestAProofNeedsNoChallenge(t *testing.T) {
	owner, _, native, _, ready := judging(t)
	native.binding.ProofCurrent, native.binding.ProofWorkspaceID = true, "work"
	ready.document = ready.document.With("connectors.secureMcp.challenge", nil)
	ready.claimed, ready.unclaimable = checkDigest, errors.New("unsafe")
	taken(t, owner, claiming)
}

func TestTheSettingsNameTheFolderOfACheck(t *testing.T) {
	owner, store, native, _, ready := judging(t)
	native.binding.ProofCurrent, native.binding.ProofDigest, native.binding.ProofWorkspaceID = true, checkDigest, "work"
	// Access that is not verified any more does not block the check.
	ready.document = ready.document.With("setup.computer.verified.configRevision", uint64(9))
	taken(t, owner, claiming)
	selected := statusSelection()
	selected.WorkspaceID = "chosen elsewhere"
	if _, _, err := owner.Prepare(ctx, checkID, selected); err != nil || store.entry().Scope.WorkspaceID != "work" {
		t.Fatal(err)
	}
	// A folder that changed since the claim is not the one of the proof.
	owner, store, native, _, ready = judging(t)
	native.binding.ProofCurrent, native.binding.ProofDigest, native.binding.ProofWorkspaceID = true, checkDigest, "work"
	taken(t, owner, claiming)
	ready.document = ready.document.With("computer.workspaces", []any{})
	if _, _, err := owner.Prepare(ctx, checkID, statusSelection()); !errors.Is(err, check.ErrRefused) || store.entry().Phase != check.Claimed {
		t.Fatal(err)
	}
	ready.document = nil
	if _, _, err := owner.Prepare(ctx, checkID, statusSelection()); !errors.Is(err, check.ErrRefused) {
		t.Fatal(err)
	}
}

// ChatGPT called the tool between the claim and the preparation, and the call
// failed: the challenge the message would carry is spent.
func TestNothingIsPreparedOverAVerificationThatGaveNoProof(t *testing.T) {
	const challenge = "visible"
	sum := sha256.Sum256([]byte(challenge))
	selected := statusSelection()
	selected.Mode, selected.Challenge, selected.ChallengeDigest = connectorcheck.Bootstrap, challenge, hex.EncodeToString(sum[:])
	for unconfirmed, want := range map[bool]check.Phase{true: check.Claimed, false: check.Prepared} {
		owner, store, native, _, _ := judging(t)
		taken(t, owner, claiming)
		native.binding.ChallengeDigest, native.binding.ProofUnconfirmed = selected.ChallengeDigest, unconfirmed
		if _, _, err := owner.Prepare(ctx, checkID, selected); errors.Is(err, check.ErrRefused) != unconfirmed || store.entry().Phase != want {
			t.Fatal(unconfirmed, err, store.entry().Phase)
		}
	}
}
