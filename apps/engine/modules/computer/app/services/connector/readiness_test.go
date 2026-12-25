package connector_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// workDocument is a connector whose runtime waits for the answer to a challenge,
// over the one verified folder "work".
const workDocument = `{"revision":7,
"computer":{"generation":1,"workspaces":[{"workspaceId":"work"}]},
"connectors":{"secureMcp":{"generation":1,"profile":"farol","tunnelId":"tunnel","tunnelClient":{"protocol":"p"},"credential":"stored",
 "chatgptApp":{"name":"app","tunnelId":"tunnel","connectorGeneration":1},
 "runtime":{"state":"ready","runtimeGeneration":"live","computerGeneration":1,"buildId":"build","connectorGeneration":1,"observedAt":"t"},
 "challenge":{"value":"v","challengeSha256":"d","runtimeGeneration":"live","computerGeneration":1,"buildId":"build","preparedAt":"t"},
 "attachment":null,"lastVerifiedAttachment":null}},
"setup":{"computer":{"verified":{"configRevision":1,"workspaceId":"work"}},
 "connect":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false}}}`

// readyDouble is the settings and the process a check asks. Its document changes
// by the real rule. saving runs before a challenge is saved.
type readyDouble struct {
	document             *document.Object
	running, unconfirmed bool
	refused              bool
	saved                int
	saving               func()
}

func (d *readyDouble) Current(context.Context) *document.Object { return d.document }
func (d *readyDouble) Running(context.Context) bool             { return d.running }
func (d *readyDouble) Unconfirmed(context.Context) bool         { return d.unconfirmed }
func (d *readyDouble) Challenge(_ context.Context, request check.ChallengeRequest, _ time.Time) capability.Recorded {
	d.saved++
	if d.saving != nil {
		d.saving()
	}
	next, err := settings.Recorded(func(s check.Settings) (check.Delta, error) { return check.PrepareChallenge(s, request, "now") })(d.document)
	if err != nil || d.refused {
		return capability.Recorded{Status: capability.RecordRefused, Code: "SETTINGS_WRITE_FAILED", Document: d.document}
	}
	d.document = next
	return capability.Recorded{Status: capability.RecordDone, Document: next}
}

// judging is holding over a connector that can carry a check and holds no proof.
func judging(t *testing.T) (*connector.ConnectionCheckOwner, *checkStoreDouble, *checkNativeDouble, *slotDouble, *readyDouble) {
	t.Helper()
	owner, store, native, slot, _ := holding(t)
	native.binding.ProofCurrent, native.binding.ProofDigest, native.binding.ProofWorkspaceID = false, "", ""
	value, err := document.Decode([]byte(workDocument))
	if err != nil {
		t.Fatal(err)
	}
	object, _ := value.(*document.Object)
	ready := &readyDouble{document: object, running: true}
	owner.Judges(connector.CheckReadiness{Records: ready, Process: ready, BuildID: "build", Now: time.Now, NewID: func() string { return "minted" }})
	return owner, store, native, slot, ready
}

// A refused check leaves nothing: no attempt, no hold and no challenge. So the
// same click may begin later.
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
		"a proof over no folder": {func(_ *readyDouble, n *checkNativeDouble) { n.binding.ProofCurrent = true }, check.CheckOwnerChanged},
	} {
		t.Run(name, func(t *testing.T) {
			owner, store, native, slot, ready := judging(t)
			usual, proofless := *ready, native.binding
			row.change(ready, native)
			if _, first, err := owner.Claim(ctx, checkID, checkDigest); !errors.Is(err, row.want) || first {
				t.Fatal(first, err)
			}
			if len(store.journal.Entries) != 0 || slot.count() != 0 || ready.saved != 0 {
				t.Fatal("it left something", store.journal.Entries, slot.count(), ready.saved)
			}
			*ready, native.binding = usual, proofless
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
	if len(store.journal.Entries) != 1 || ready.saved != 0 {
		t.Fatal(store.journal.Entries, ready.saved)
	}
}

func TestAChallengeIsMadeOnlyForANewCheckThatHasNone(t *testing.T) {
	const challenge = "connectors.secureMcp.challenge"
	for name, row := range map[string]struct {
		change func(*readyDouble, *checkNativeDouble)
		saved  int
	}{
		"a challenge of this runtime": {func(*readyDouble, *checkNativeDouble) {}, 0},
		"no challenge":                {func(d *readyDouble, _ *checkNativeDouble) { d.document = d.document.With(challenge, nil) }, 1},
		"a challenge of another runtime": {func(d *readyDouble, _ *checkNativeDouble) {
			d.document = d.document.With(challenge+".runtimeGeneration", "earlier")
		}, 1},
		"no challenge and a proof": {func(d *readyDouble, n *checkNativeDouble) {
			d.document = d.document.With(challenge, nil)
			n.binding.ProofCurrent, n.binding.ProofWorkspaceID = true, "work"
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			owner, store, native, _, ready := judging(t)
			row.change(ready, native)
			// The attempt is recorded first: a click that is lost here made none.
			ready.saving = func() {
				if store.entry().Phase != check.Claimed {
					t.Error("saved before the attempt")
				}
			}
			taken(t, owner, claiming, claiming)
			if ready.saved != row.saved {
				t.Fatal(ready.saved)
			}
			if row.saved == 0 {
				return
			}
			// It is in the document when the claim answers, so before a preparation.
			digest := sha256.Sum256([]byte("minted"))
			if ready.document.Text(challenge+".value") != "minted" || ready.document.Text(challenge+".runtimeGeneration") != "live" ||
				ready.document.Text(challenge+".challengeSha256") != hex.EncodeToString(digest[:]) {
				t.Fatal(ready.document.Get(challenge))
			}
		})
	}
}

// The attempt stays when its challenge was not saved: the desktop finds none and
// refuses it before anything is sent.
func TestAChallengeThatWasNotSavedIsNotShown(t *testing.T) {
	owner, store, _, _, ready := judging(t)
	ready.document, ready.refused = ready.document.With("connectors.secureMcp.challenge", nil), true
	taken(t, owner, claiming, refusing)
	if ready.saved != 1 || ready.document.Get("connectors.secureMcp.challenge") != nil || store.entry().Phase != check.RefusedBeforeSend {
		t.Fatal(ready.saved, store.entry().Phase)
	}
}

// The connector's own challenge is the one of its start. One made later is not
// it, so such a check is refused before a Send.
func TestAChallengeMadeAfterTheStartIsRefusedByThePreparation(t *testing.T) {
	owner, store, native, _, ready := judging(t)
	ready.document = ready.document.With("connectors.secureMcp.challenge", nil)
	taken(t, owner, claiming)
	selected := statusSelection()
	selected.Mode, selected.Challenge = check.Bootstrap, "minted"
	selected.ChallengeDigest = ready.document.Text("connectors.secureMcp.challenge.challengeSha256")
	if _, _, err := owner.Prepare(ctx, checkID, selected); !errors.Is(err, check.ErrRefused) || store.entry().Phase != check.Claimed || native.armed != 0 {
		t.Fatal(err, store.entry().Phase)
	}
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
