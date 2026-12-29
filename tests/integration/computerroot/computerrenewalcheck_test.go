package computerroot_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

// checkReadyFixture is saved settings and a client that can carry a check of the
// challenge the connector was opened with, which nothing consumed.
type checkReadyFixture struct{ document *document.Object }

func (f checkReadyFixture) Current(context.Context) *document.Object { return f.document }
func (checkReadyFixture) Serving(context.Context) bool               { return true }
func (checkReadyFixture) Unconfirmed(context.Context) bool           { return false }
func (checkReadyFixture) Claimed(string) (bool, error)               { return false, nil }

func (checkReadyFixture) Fence() *check.FenceRecovery {
	return &check.FenceRecovery{Status: "reconciled"}
}
func (checkReadyFixture) Attach(_ context.Context, scope check.AppScope, admit func() bool) check.AttachmentRecord {
	if !admit() || scope.WorkspaceID == nil || *scope.WorkspaceID != "work" {
		return check.AttachmentChanged
	}
	return check.AttachmentRecorded
}

func statusReady(t *testing.T) checkReadyFixture {
	t.Helper()
	digest := sha256.Sum256([]byte("visible-challenge"))
	ready := newCheckReadyFixture(t, hex.EncodeToString(digest[:]))
	ready.document = ready.document.With("connectors.secureMcp.chatgptApp.name", "Farol")
	return ready
}

func newCheckReadyFixture(t *testing.T, challenge string) checkReadyFixture {
	t.Helper()
	value, err := document.Decode([]byte(strings.ReplaceAll(`{"revision":7,
"computer":{"generation":1,"workspaces":[{"workspaceId":"work"}]},
"connectors":{"secureMcp":{"generation":1,"profile":"farol","tunnelId":"tunnel","tunnelClient":{"protocol":"p"},"credential":"stored",
 "chatgptApp":{"name":"app","tunnelId":"tunnel","connectorGeneration":1},
 "runtime":{"state":"ready","runtimeGeneration":"live","computerGeneration":1,"buildId":"build","connectorGeneration":1,"observedAt":"t"},
 "challenge":{"value":"v","challengeSha256":"#C","runtimeGeneration":"live","computerGeneration":1,"buildId":"build","preparedAt":"t"},
 "attachment":null,"lastVerifiedAttachment":null}},
"setup":{"computer":{"verified":{"configRevision":1,"workspaceId":"work"}},
 "connect":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false}}}`, "#C", challenge)))
	if err != nil {
		t.Fatal(err)
	}
	object, _ := value.(*document.Object)
	return checkReadyFixture{document: object}
}

// A Mac that slept through the twelve hours of the approval asks for a check
// first of all. The claim renews what the owner's settings still grant, and
// nothing that was withdrawn or was never renewable: then no attempt is stored.
func TestACheckClaimedPastTheApprovalRenewsOnlyStandingAccess(t *testing.T) {
	const id = "0311add3-b03c-4f89-b916-aea6a0a39246"
	for _, row := range []struct {
		name      string
		renewable bool
		change    func(*computerConnector, *renewalStoreFixture)
		updates   int
		want      error
	}{
		{"standing access", true, func(*computerConnector, *renewalStoreFixture) {}, 1, nil},
		{"withdrawn access", true, func(s *computerConnector, _ *renewalStoreFixture) { _, _ = s.root.rootState().Withdraw() }, 0, check.CheckUnreadable},
		{"access that is not renewed", false, func(*computerConnector, *renewalStoreFixture) {}, 0, check.CheckUnreadable},
		{"another saved policy", true, func(_ *computerConnector, store *renewalStoreFixture) {
			store.approval.Workspaces[0].RootIdentity.Inode = "changed"
		}, 0, check.CheckUnreadable},
		{"a renewal that was not written", true, func(_ *computerConnector, store *renewalStoreFixture) {
			store.beforeUpdate = func() error { return errors.New("no space") }
		}, 1, check.CheckUnreadable},
	} {
		t.Run(row.name, func(t *testing.T) {
			s, store, _, input := unopenedRenewalFixture(t, row.renewable)
			digest := sha256.Sum256([]byte("visible-challenge"))
			challenge := hex.EncodeToString(digest[:])
			input.ChallengeSha256 = &challenge
			connectorOpen(t, s, "open", input)
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(base, "farol-state", "go-core", "computer")
			if err = os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			attempts, err := accessrepo.Create(root, accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, store.clock)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = attempts.Close() })
			owner, _ := heldCheck(t, attempts, s, newCheckReadyFixture(t, challenge))

			store.clock.now = store.approval.ExpiresAt.Add(time.Millisecond)
			row.change(s, store)
			_, first, err := owner.Claim(context.Background(), id, strings.Repeat("a", 64))
			if !errors.Is(err, row.want) || first != (row.want == nil) || store.updates != row.updates {
				t.Fatal(first, err, store.updates)
			}
			if _, stored, err := attempts.CheckStatus(context.Background(), id); err != nil || stored != first {
				t.Fatal("stored", stored, err)
			}
		})
	}
}
