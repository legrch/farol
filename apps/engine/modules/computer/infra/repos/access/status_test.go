package access

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/tests/support/closeprobe"
)

func TestARefusedStoredJournalSynthesizesNoApproval(t *testing.T) {
	f := fixtureState(t)
	s := openLaid(t, f, "refused-intent")
	if v, err := s.Status(context.Background()); err != nil || v.ApprovalPresent {
		t.Fatal("refusal synthesized approval", v, err)
	}
}

// The journal a Store opened is the one it answers over.
func TestStoredJournalChangedUnderAStoreClosesIt(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(string) error{
		"replaced": func(path string) error {
			raw, err := os.ReadFile(filepath.Join("internal", "document", "testdata", "refused-prepared.json"))
			if err != nil {
				return err
			}
			return os.WriteFile(path, raw, 0600)
		},
		"removed": os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			s := openLaid(t, f, "refused-intent")
			status(t, s)
			path := filepath.Join(f.root, transitionName)
			if err := change(path); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Status(ctx); err == nil {
				t.Fatal("changed journal retained admission")
			}
			if err := os.WriteFile(path, storedJournal(t, "refused-intent"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Status(ctx); err == nil {
				t.Fatal("poisoned owner revived")
			}
		})
	}
}

// Damaged custody is refused as before: nothing releases what cannot be read.
func TestStopReleaseRefusesDamagedCustody(t *testing.T) {
	ctx := context.Background()
	f := fixtureState(t)
	approve(t, f)
	stopAt(t, f, 1, journal.StopEffectIntent)
	store := restored(t, f)
	if err := os.Remove(filepath.Join(f.root, stopWitnessName)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SettleInheritedStop(ctx, true); err == nil {
		t.Fatal("released over a missing witness")
	}
	if _, err := store.Status(ctx); err == nil {
		t.Fatal("admission without its witness")
	}
}

func TestStopStoreFreshWithoutWitnessLeavesOriginalApprovalGateUnchanged(t *testing.T) {
	f := fixtureState(t)
	s, err := f.store.StopStatus(context.Background())
	if err != nil || s.Present || s.Restricted || !s.Ledger.Valid() || len(s.Ledger.Entries) != 0 {
		t.Fatal("fresh empty Store invented Stop custody", err)
	}
	approve(t, f)
	if _, err := f.store.Status(context.Background()); err != nil {
		t.Fatal("fresh ordinary admission was blocked", err)
	}
}

// A full ledger gives its oldest finished entry up to a successor: an owner
// reaches thirty-two changes without any crash.
func TestStopKnownPreDispatchRefusalAndBoundedTerminalSuccession(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	for n := 1; n <= journal.MaxStopEntries; n++ {
		r := admittedStop(t, f, n)
		if err := refuseStop(ctx, f.store, r.OperationID); err != nil {
			t.Fatal(n, err)
		}
		s, err := f.store.StopStatus(ctx)
		if err != nil || s.Restricted || s.Ledger.Entries[n-1].Phase != journal.StopRefusedBeforeDispatch {
			t.Fatal(n, "known no-dispatch refusal stayed pending", err)
		}
		if _, err := f.store.Status(ctx); err != nil {
			t.Fatal(n, "ordinary next command was blocked", err)
		}
	}
	next := admittedStop(t, f, journal.MaxStopEntries+1)
	if err := refuseStop(ctx, f.store, next.OperationID); err != nil {
		t.Fatal(err)
	}
	reopened := restored(t, f)
	s, err := reopened.StopStatus(ctx)
	if err != nil || s.Restricted || len(s.Ledger.Entries) != journal.MaxStopEntries ||
		s.Ledger.Entries[0].Request != stopStoreRequest(f, 2) || s.Ledger.Entries[journal.MaxStopEntries-1].Request != next {
		t.Fatal("the oldest entry alone did not go", err)
	}
}

// The lost acknowledgement of a withdrawal: the protected approval is unchanged
// and the recorded operation still restricts.
func TestContinuityRestartLostAckCannotAdmitSecondWithIdenticalProtectedBytes(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approve(t, f)
	revision, protected := f.store.current.Revision, f.store.digest
	reopened := openLaid(t, f, "withdraw-intent")
	observed, err := reopened.TransitionStatus(ctx)
	if err != nil || !observed.Restricted || observed.Delivery != "not_recorded" || observed.Journal.Entries[0].Phase != journal.WithdrawIntent {
		t.Fatal("lost original receipt", err)
	}
	if reopened.current.Revision != revision || reopened.digest != protected {
		t.Fatal("visible approval changed unexpectedly")
	}
	if _, err := reopened.Status(ctx); err == nil {
		t.Fatal("restart bypassed unresolved original")
	}
}

func TestReadCloseFailureCannotReturnBytesOrDiscloseSnapshot(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct=%t", direct), func(t *testing.T) {
			f := fixtureState(t)
			p := closeprobe.New(t)
			cause := &closeprobe.Receipt{Owner: "read"}
			p.FileFaultAt, p.FileCause = 1, cause
			f.faults.CloseFD, f.faults.CloseFile = p.CloseFD, p.CloseFile
			var err error
			if direct {
				var raw []byte
				raw, err = f.store.disk.Read()
				if raw != nil {
					t.Fatal("uncertain read returned bytes")
				}
			} else {
				var value Status
				value, err = f.store.Status(context.Background())
				if value != (Status{}) || !f.store.poisoned {
					t.Fatal("uncertain read returned a live status")
				}
			}
			if fault.OutcomeUnknown(err) || !errors.Is(err, cause) {
				t.Fatal("lost read close receipt was hidden")
			}
			closeprobe.SafeStoreError(t, err)
			visits := 0
			if err := f.store.WithSnapshot(context.Background(), repoport.WithSnapshotParams{
				ParticipantID: "main",
				Inspect:       func(authority.Snapshot) error { visits++; return nil },
			}); err == nil || visits != 0 || p.FileCalls != 1 {
				t.Fatal("owner reused/disclosed state after uncertain read cleanup")
			}
			first := f.store.Close()
			if !errors.Is(first, cause) || f.store.Close() != first {
				t.Fatal("later Close erased read cleanup uncertainty")
			}
			closeprobe.SafeStoreError(t, first)
			assertConsumed(t, f.store.disk, p, 2)
		})
	}
}
