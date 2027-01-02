package access

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/tests/support/journalfixture"
)

var transitionIntent = journal.Request{
	OperationID:        "11111111-1111-4111-8111-111111111111",
	RequestDigest:      strings.Repeat("a", 64),
	ConsentDigest:      strings.Repeat("b", 64),
	ProfileID:          testBinding.ProfileID,
	OwnerID:            testBinding.OwnerID,
	ComputerID:         testBinding.ComputerID,
	WorkspaceID:        "workspace",
	Root:               "/Users/example",
	ExpectedRevision:   "4",
	ExpectedGeneration: "3",
	BootUUID:           "33333333-3333-4333-8333-333333333333",
	HostLifetimeID:     "host-lifetime",
}

var transitionProof = journal.Receipt{
	EffectID: "native-1",
	Digest:   strings.Repeat("c", 64),
}

func TestNoStoredTransitionRestrictsNothing(t *testing.T) {
	f := fixtureState(t)
	if state, err := f.store.TransitionStatus(context.Background()); err != nil || state.Present || state.Restricted {
		t.Fatal("absent journal restricted", err)
	}
}

// linkTransition lays the child that names a finished Stop as its parent, as an
// earlier version stored it, waiting or refused, and opens the Store again.
func linkTransition(t *testing.T, f stateFixture, child journal.Request, parentID string, phase journal.Phase) (*Repo, journal.AdmissionLink) {
	t.Helper()
	parent, found := f.store.stops.Find(parentID)
	if !found {
		t.Fatal("no such Stop", parentID)
	}
	link := journal.AdmissionLink{
		ParentOperationID:  parentID,
		CertificateDigest:  strings.Repeat("9", 64),
		Mode:               parent.Request.ChildMode,
		ChildIntentDigest:  parent.Request.ChildIntentDigest,
		FullRequestDigest:  child.RequestDigest,
		SettingsRevision:   parent.SettingsAck.Revision,
		SettingsGeneration: parent.SettingsAck.ComputerGeneration,
		SettingsDigest:     parent.SettingsAck.DocumentDigest,
	}
	entry := journal.Entry{
		Request: child,
		Parent:  &link,
		Phase:   phase,
	}
	if phase == journal.Refused {
		entry.CleanupAck = transitionProof
		entry.Certificate = &journal.Certificate{
			Kind:          phase,
			RequestDigest: child.RequestDigest,
			ConsentDigest: child.ConsentDigest,
			Cleanup:       transitionProof,
		}
	}
	raw := journalfixture.Child(t, f.store.binding.ProfileID, f.store.binding.OwnerID, f.store.binding.ComputerID, entry)
	layJournal(t, f, raw, true)
	s, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, link
}

func TestContinuityWALRemovalCorruptionCannotResumeLegacyApproval(t *testing.T) {
	f := fixtureState(t)
	s := openLaid(t, f, "intent")
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(filepath.Join(f.root, transitionName)); e != nil {
		t.Fatal(e)
	}
	if s, e := Open(f.root, testBinding, f.clock); e == nil {
		s.Close()
		t.Fatal("missing WAL erased fence")
	}
}

// storedJournal is one testdata file, the bytes stored for testBinding.
func storedJournal(t *testing.T, name string) []byte {
	t.Helper()
	return journalfixture.Read(t, filepath.Join("internal", "document", "testdata"), name)
}

// layJournal closes f's store and lays raw beside it, with the marker or, as a
// crash after the first write left it, without.
func layJournal(t *testing.T, f stateFixture, raw []byte, marked bool) {
	t.Helper()
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, transitionName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if marked {
		if err := os.WriteFile(filepath.Join(f.root, lockName), []byte(journalMarker), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func openLaid(t *testing.T, f stateFixture, name string) *Repo {
	t.Helper()
	layJournal(t, f, storedJournal(t, name), true)
	s, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(name, err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// A start reads a stored journal, restricts as it says, leaves its bytes and
// completes the marker a crash did not leave.
func TestStoredJournalKeepsItsRestrictionThroughAStart(t *testing.T) {
	ctx := context.Background()
	for _, row := range journalfixture.Rows {
		for _, marked := range []bool{true, false} {
			t.Run(fmt.Sprint(row.Name, " marked ", marked), func(t *testing.T) {
				f := fixtureState(t)
				approve(t, f)
				raw := storedJournal(t, row.Name)
				layJournal(t, f, raw, marked)
				s, err := Open(f.root, testBinding, f.clock)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				state, err := s.TransitionStatus(ctx)
				if err != nil || !state.Present || state.Restricted != row.Restricted || state.Delivery != "not_recorded" {
					t.Fatal(state, err)
				}
				phases := []journal.Phase{}
				for _, entry := range state.Journal.Entries {
					phases = append(phases, entry.Phase)
				}
				if want, err := document.DecodeJournal(testBinding, raw); err != nil || !reflect.DeepEqual(state.Journal, want) || !slices.Equal(phases, row.Phases) {
					t.Fatal("changed entries", phases, err)
				}
				if held, err := s.HasApproval(ctx); err != nil || !held {
					t.Fatal("approval history", held, err)
				}
				current, err := s.Status(ctx)
				if (err != nil) != row.Restricted || !row.Restricted && !current.ApprovalPresent {
					t.Fatal("restriction", current, err)
				}
				if row.Restricted {
					revision := s.current.Revision
					if err := s.UpdateApproval(ctx, repoport.ApprovalParams{
						Revision: revision,
						Approval: f.approval.Clone(),
					}); err == nil || fault.OutcomeUnknown(err) {
						t.Fatal("publication under a restriction", err)
					}
					if _, err := s.Admit(ctx, repoport.AdmitParticipantParams{
						Revision:    revision,
						Admission:   f.admission,
						Participant: f.participant,
					}); err == nil {
						t.Fatal("admission under a restriction")
					}
					if err := s.RevokeApproval(ctx, revision); err == nil {
						t.Fatal("revocation under a restriction")
					}
					if err := s.WithOwnerApproval(ctx, func(Status, *authority.Approval) error { t.Fatal("exposed"); return nil }); err == nil {
						t.Fatal("protected read under a restriction")
					}
					if _, first, err := s.BeginStop(ctx, stopStoreRequest(f, 1)); !errors.Is(err, domain.ErrStopPending) || first {
						t.Fatal("Stop admitted under a restriction", err)
					}
				}
				stored, err := os.ReadFile(filepath.Join(f.root, transitionName))
				if err != nil || !bytes.Equal(stored, raw) {
					t.Fatal("a start changed the journal", err)
				}
				if mark, err := os.ReadFile(filepath.Join(f.root, lockName)); err != nil || string(mark) != journalMarker {
					t.Fatal("marker", mark, err)
				}
			})
		}
	}
}

func TestStoredJournalRefusals(t *testing.T) {
	replaced := func(name, old, new string) func(*testing.T) []byte {
		return func(t *testing.T) []byte {
			raw := storedJournal(t, name)
			changed := bytes.Replace(raw, []byte(old), []byte(new), 1)
			if bytes.Equal(raw, changed) {
				t.Fatal("nothing replaced", old)
			}
			return changed
		}
	}
	for name, damaged := range map[string]func(*testing.T) []byte{
		"truncated":        func(t *testing.T) []byte { return storedJournal(t, "intent")[:40] },
		"empty":            func(*testing.T) []byte { return []byte{} },
		"trailing data":    func(t *testing.T) []byte { return append(storedJournal(t, "intent"), '\n') },
		"unknown field":    replaced("intent", `"schema":1,`, `"schema":1,"extra":1,`),
		"unknown schema":   replaced("intent", `"schema":1,`, `"schema":3,`),
		"downgraded link":  replaced("linked", `"schema":2,`, `"schema":1,`),
		"wrong profile":    replaced("intent", `"profileId":"disposable-profile"`, `"profileId":"other-profile"`),
		"wrong owner":      replaced("intent", `"ownerId":"owner"`, `"ownerId":"other-owner"`),
		"wrong computer":   replaced("intent", `"computerId":"computer"`, `"computerId":"other-computer"`),
		"unknown phase":    replaced("intent", `"phase":"intent"`, `"phase":"invented"`),
		"lost certificate": replaced("committed", `"certificate":{"kind":"committed"`, `"certificate":{"kind":"refused"`),
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureState(t)
			layJournal(t, f, damaged(t), true)
			if s, err := Open(f.root, testBinding, f.clock); err == nil {
				s.Close()
				t.Fatal("damaged journal opened")
			}
		})
	}
}

func TestStoredJournalRestoreRequiresExactSync(t *testing.T) {
	for _, kind := range []string{"file", "directory"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			layJournal(t, f, storedJournal(t, "refused-intent"), false)
			fileSyncs, directorySyncs := 0, 0
			// The access snapshot is confirmed first; the journal second.
			s, err := openWithDisk(f.root, testBinding, f.clock, false, func(root string) (*disk.Disk, error) {
				operations := disk.Native()
				operations.SyncSnapshot = func(fd int) error {
					fileSyncs++
					if kind == "file" && fileSyncs == 2 {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				operations.SyncDirectory = func(fd int) error {
					directorySyncs++
					if kind == "directory" && directorySyncs == 2 {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				return disk.Open(context.Background(), root, operations)
			})
			if err == nil {
				s.Close()
				t.Fatal("unsynced journal accepted")
			}
			if !fault.OutcomeUnknown(err) {
				t.Fatal("classification", err)
			}
			if mark, err := os.ReadFile(filepath.Join(f.root, lockName)); err != nil || len(mark) != 0 {
				t.Fatal("marked before the journal was confirmed", mark, err)
			}
		})
	}
}
