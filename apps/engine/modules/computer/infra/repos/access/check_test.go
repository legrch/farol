package access

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorcheck "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"golang.org/x/sys/unix"
)

func TestConnectionCheckStatusNeverClaimsBootstrapAndRequiresExactOriginalReceipt(t *testing.T) {
	f := checkFixture(t)
	e := prepareCheck(t, f, connectorcheck.Status)
	ctx := context.Background()
	if _, first, err := f.store.AdvanceConnectionCheck(ctx, e.Request.OperationID, check.DispatchIntent, nil); err != nil || !first {
		t.Fatal(err)
	}
	if _, err := os.Stat(fusePath(f, e.Scope.ChallengeDigest)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("status consumed bootstrap fuse", err)
	}
	wrong := &check.Receipt{Kind: "status", CheckID: checkRequest(2).OperationID, Digest: checkHash("receipt")}
	if _, _, err := f.store.AdvanceConnectionCheck(ctx, e.Request.OperationID, check.Verified, wrong); err == nil {
		t.Fatal("wrong nonce accepted")
	}
	right := &check.Receipt{Kind: "status", CheckID: e.Scope.CheckID, Digest: checkHash("receipt")}
	if _, _, err := f.store.AdvanceConnectionCheck(ctx, e.Request.OperationID, check.Verified, right); err != nil {
		t.Fatal(err)
	}
	reopened := restored(t, f)
	observed, first, err := reopened.ClaimConnectionCheck(ctx, e.Request)
	if err != nil || first || observed.Phase != check.Verified || observed.Receipt == nil || *observed.Receipt != *right {
		t.Fatal("terminal original lost", err)
	}
	if _, first, err := reopened.ClaimConnectionCheck(ctx, checkRequest(2)); err != nil || !first {
		t.Fatal("known terminal blocked independent check", err)
	}
}
func TestConnectionCheckIntentSyncFailureRetainsOriginalAcrossReopen(t *testing.T) {
	f := checkFixture(t)
	e := prepareCheck(t, f, connectorcheck.Status)
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	if _, permit, err := f.store.AdvanceConnectionCheck(context.Background(), e.Request.OperationID, check.DispatchIntent, nil); !OutcomeUnknown(err) || permit {
		t.Fatal("uncertain intent permitted Send", err)
	}
	reopened := restored(t, f)
	seen, ok, err := reopened.CheckStatus(context.Background(), e.Request.OperationID)
	if err != nil || !ok || seen.Phase != check.DispatchIntent || reopened.activeCheckID != "" {
		t.Fatal("restart lost uncertain intent", err)
	}
	if _, _, err := reopened.AdvanceConnectionCheck(context.Background(), e.Request.OperationID, check.RefusedBeforeSend, nil); err == nil {
		t.Fatal("restart invented no-send certainty")
	}
}
func TestConnectionCheckFirstPresenceOrphanAndNoncanonicalBytesFailClosed(t *testing.T) {
	for _, file := range []checkJournalFile{legacyCheckFile, historyCheckFile} {
		t.Run("witness-without-ledger-"+file.name, func(t *testing.T) {
			f := checkFixture(t)
			if err := f.store.disk.mark(file.witnessed()); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			s, err := Open(f.root, testBinding, f.clock)
			if s != nil {
				s.Close()
			}
			if err == nil {
				t.Fatal("missing first ledger became empty")
			}
		})
	}
	j := check.Journal{Entries: []check.Entry{{Request: checkRequest(1), Phase: check.Claimed}}}
	raw, err := encodeConnectionChecks(testBinding, j)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{append(append([]byte{}, raw...), '\n'), bytes.Replace(raw, []byte(`"schema":1`), []byte(`"schema":1,"schema":1`), 1), bytes.Replace(raw, []byte(`"schema":1`), []byte(`"schema":1,"extra":true`), 1)} {
		if _, err := decodeConnectionChecks(testBinding, bad); err == nil {
			t.Fatal("noncanonical bytes accepted")
		}
	}
	raw, err = encodeConnectionCheckHistory(testBinding, j, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{append(append([]byte{}, raw...), '\n'), bytes.Replace(raw, []byte(`"schema":2`), []byte(`"schema":2,"schema":2`), 1), bytes.Replace(raw, []byte(`"schema":2`), []byte(`"schema":2,"extra":true`), 1), bytes.Replace(raw, []byte(`"schema":2`), []byte(`"schema":1`), 1), bytes.Replace(raw, []byte(`"legacyDigest":""`), []byte(`"legacyDigest":"ABC"`), 1)} {
		if _, _, err := decodeConnectionCheckHistory(testBinding, bad); err == nil {
			t.Fatal("noncanonical history bytes accepted", string(bad))
		}
	}
}

// A rollback that ran checks, then a roll-forward: the predecessor's own new
// attempts are imported and kept; nothing either build recorded is lost.
func TestConnectionCheckRollForwardImportsPredecessorAttempts(t *testing.T) {
	f := checkFixture(t)
	writePredecessorJournal(t, f.store, verifiedEntry(1))
	f.store = restored(t, f)
	supersedeAfterIntent(t, f.store, 2)
	supersedeAfterIntent(t, f.store, 3)
	// Rolled back: the predecessor sees only its own journal and appends.
	writePredecessorJournal(t, f.store, verifiedEntry(1), verifiedEntry(4), intentEntry(5))
	f.store = restored(t, f)
	want := map[int]check.Phase{1: check.Verified, 2: check.OutcomeUnknown, 3: check.DispatchIntent, 4: check.Verified, 5: check.OutcomeUnknown}
	for n, phase := range want {
		if got := phaseOf(t, f.store, n); got != phase {
			t.Fatal("after roll-forward", n, got, "want", phase)
		}
	}
	if _, first, err := f.store.ClaimConnectionCheck(context.Background(), checkRequest(5)); err != nil || first {
		t.Fatal("imported predecessor attempt became fresh", err)
	}
	// The next write persists the import; a later restart is unchanged.
	if _, first, err := f.store.ClaimConnectionCheck(context.Background(), checkRequest(6)); err != nil || !first {
		t.Fatal(err)
	}
	f.store = restored(t, f)
	want[3], want[6] = check.OutcomeUnknown, check.Claimed
	for n, phase := range want {
		if got := phaseOf(t, f.store, n); got != phase {
			t.Fatal("after persisting the import", n, got, "want", phase)
		}
	}
	if err := predecessorAccepts(f.root, testBinding); err != nil {
		t.Fatal("0.5.24 would refuse to open the Store:", err)
	}
}

// The two journals never disagree silently: a different attempt under a known
// ID, or a predecessor journal changed during this lifetime, fails closed.
func TestConnectionCheckPredecessorConflictFailsClosed(t *testing.T) {
	t.Run("same-id-different-attempt", func(t *testing.T) {
		f := checkFixture(t)
		supersedeAfterIntent(t, f.store, 1)
		history, err := f.store.disk.readConnectionChecks(historyCheckFile)
		if err != nil {
			t.Fatal(err)
		}
		writePredecessorJournal(t, f.store, verifiedEntry(1))
		if err := f.store.Close(); err != nil {
			t.Fatal(err)
		}
		if s, err := Open(f.root, testBinding, f.clock); err == nil {
			s.Close()
			t.Fatal("conflicting predecessor attempt was merged")
		}
		after, err := os.ReadFile(filepath.Join(f.root, historyCheckFile.name))
		if err != nil || !bytes.Equal(after, history) {
			t.Fatal("refused open changed the history", err)
		}
	})
	t.Run("changed-during-lifetime", func(t *testing.T) {
		f := checkFixture(t)
		writePredecessorJournal(t, f.store, verifiedEntry(1))
		if _, _, err := f.store.CheckStatus(context.Background(), checkRequest(1).OperationID); err == nil {
			t.Fatal("a predecessor journal written behind the owner was accepted")
		}
	})
}
