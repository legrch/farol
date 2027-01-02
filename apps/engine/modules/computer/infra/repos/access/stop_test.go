package access

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/tests/support/stopfixture"
)

// These are disposable real-store/on-disk fixtures. They do not exercise the
// native lifecycle owner, TS Settings writer, IPC, Darwin, or production boot.
func stopStoreRequest(f stateFixture, n int) journal.StopRequest {
	return stopfixture.Request(testBinding.ProfileID, testBinding.OwnerID, testBinding.ComputerID, f.workspace, n)
}

func admittedStop(t *testing.T, f stateFixture, n int) journal.StopRequest {
	t.Helper()
	r := stopStoreRequest(f, n)
	e, admitted, err := f.store.BeginStop(context.Background(), r)
	if err != nil || !admitted || e.Phase != journal.StopAdmissionIntent || e.Request != r {
		t.Fatalf("original Stop admission unconfirmed: %v", err)
	}
	return r
}

// refuseStop records that original Stop id was refused before any effect, the
// terminal entry that a saved ledger may hold.
func refuseStop(ctx context.Context, s *Repo, id string) error {
	entry, _ := s.stops.Find(id)
	entry.Phase, entry.Refusal = journal.StopRefusedBeforeDispatch, "cancelled_before_dispatch"
	return s.AdvanceStop(ctx, id, entry)
}

func TestStopStrictRestoreRefusesMissingForeignAndMalformedWitnessOrLedger(t *testing.T) {
	for _, kind := range []string{
		"missing-ledger", "missing-witness", "ledger-schema", "ledger-extra",
		"ledger-duplicate", "ledger-trailing", "ledger-binding", "ledger-mode",
		"ledger-symlink", "witness-mode", "witness-corrupt", "witness-symlink",
	} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			admittedStop(t, f, 1)
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			ledger := filepath.Join(f.root, stopLedgerName)
			witness := filepath.Join(f.root, stopWitnessName)
			raw, err := os.ReadFile(ledger)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "missing-ledger":
				err = os.Remove(ledger)
			case "missing-witness":
				err = os.Remove(witness)
			case "ledger-schema":
				err = os.WriteFile(ledger, []byte(strings.Replace(string(raw), `"schema":1`, `"schema":2`, 1)), 0600)
			case "ledger-extra":
				err = os.WriteFile(ledger, []byte(strings.Replace(string(raw), `"schema":1`, `"schema":1,"extra":true`, 1)), 0600)
			case "ledger-duplicate":
				err = os.WriteFile(ledger, []byte(strings.Replace(string(raw), `"schema":1`, `"schema":1,"schema":1`, 1)), 0600)
			case "ledger-trailing":
				err = os.WriteFile(ledger, append(raw, []byte("{}")...), 0600)
			case "ledger-binding":
				err = os.WriteFile(ledger, []byte(strings.Replace(string(raw), testBinding.ProfileID, "foreign-profile", 1)), 0600)
			case "ledger-mode":
				err = os.Chmod(ledger, 0644)
			case "ledger-symlink":
				if err = os.Rename(ledger, filepath.Join(f.home, "old-ledger")); err == nil {
					err = os.Symlink(filepath.Join(f.home, "old-ledger"), ledger)
				}
			case "witness-mode":
				err = os.Chmod(witness, 0644)
			case "witness-corrupt":
				err = os.WriteFile(witness, []byte("X\n"), 0600)
			case "witness-symlink":
				if err = os.Rename(witness, filepath.Join(f.home, "old-witness")); err == nil {
					err = os.Symlink(filepath.Join(f.home, "old-witness"), witness)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			restored, err := Open(f.root, testBinding, f.clock)
			if restored != nil {
				restored.Close()
				t.Fatal("unsafe original Stop custody restored")
			}
			if err == nil {
				t.Fatal("missing or corrupt prerequisite became fresh authority")
			}
		})
	}
}

func TestStopLedgerCannotBePresentWithoutIndependentFirstWitness(t *testing.T) {
	f := fixtureState(t)
	raw, err := document.EncodeStopLedger(testBinding, journal.StopLedger{Entries: []journal.StopEntry{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, stopLedgerName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if restored, err := Open(f.root, testBinding, f.clock); err == nil {
		restored.Close()
		t.Fatal("unwitnessed foreign ledger adopted")
	}
}

// A full journal whose oldest entry a transition names keeps it and gives up the
// next.
func TestStopFullLedgerKeepsTheNamedParentAndGivesUpTheNext(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	child := linkedChildRequest(f)
	parent := completeLinkedStopFixture(t, f, child)
	f.store, _ = linkTransition(t, f, child, parent.OperationID, journal.Refused)
	for n := 2; n <= journal.MaxStopEntries; n++ {
		if err := refuseStop(ctx, f.store, admittedStop(t, f, n).OperationID); err != nil {
			t.Fatal(n, err)
		}
	}
	last := admittedStop(t, f, journal.MaxStopEntries+1)
	s, err := f.store.StopStatus(ctx)
	if err != nil || len(s.Ledger.Entries) != journal.MaxStopEntries || s.Ledger.Entries[0].Request != parent ||
		s.Ledger.Entries[1].Request != stopStoreRequest(f, 3) || s.Ledger.Entries[journal.MaxStopEntries-1].Request != last {
		t.Fatal("the second oldest entry alone did not go", err)
	}
}

// Real protected Store publications and reopen, but effect ACKs here are
// synthetic: native Go connector, lifecycle and ProductSettings owners are NOT
// invoked. These tests cannot qualify installed continuity or different-boot
// recovery. The C4 linkage is the only consumption publication.
func linkedChildRequest(f stateFixture) journal.Request {
	r := transitionIntent
	r.OperationID = "66666666-6666-4666-8666-666666666666"
	r.RequestDigest = strings.Repeat("f", 64)
	r.ConsentDigest = strings.Repeat("c", 64)
	r.WorkspaceID = "work"
	r.Root = f.workspace
	r.ExpectedRevision = "2"
	r.ExpectedGeneration = "3"
	r.BootUUID = "22222222-2222-4222-8222-222222222222"
	r.HostLifetimeID = "host"
	return r
}

func completeLinkedStopFixture(t *testing.T, f stateFixture, child journal.Request) journal.StopRequest {
	t.Helper()
	// C4 admission now requires an actual current qualified Go approval,
	// independently of the historical ProductSettings ACK. This fixture
	// creates one before C7 original Stop custody is admitted.
	approve(t, f)
	r := stopStoreRequest(f, 1)
	r.CommandKind = "computer.confirm-workspace"
	r.ChildOperationID = child.OperationID
	r.ChildMode = "legacy-confirm"
	r.ChildIntentDigest = strings.Repeat("f", 64)
	r.ConsentDigest = child.ConsentDigest
	ctx := context.Background()
	original, admitted, err := f.store.BeginStop(ctx, r)
	if err != nil || !admitted {
		t.Fatal("original admission before synthetic Stop", err)
	}
	update := func(next journal.StopEntry) {
		t.Helper()
		if err := f.store.AdvanceStop(ctx, r.OperationID, next); err != nil {
			t.Fatal("original phase", next.Phase, err)
		}
	}
	original.Phase = journal.StopEffectIntent
	update(original)
	original.Closure = &journal.StopClosure{
		EffectID:            r.StopEffectID,
		BackendGeneration:   r.BackendGeneration,
		RuntimeID:           r.RuntimeID,
		LifecycleID:         "77777777-7777-4777-8777-777777777777",
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  "88888888-8888-4888-8888-888888888888",
		ClosureDigest:       strings.Repeat("a", 64),
	}
	original.Phase = journal.StopAcknowledged
	update(original)
	original.SettingsIntent = &journal.StopSettingsPlan{
		EffectID:            r.SettingsEffectID,
		ExpectedRevision:    r.ExpectedRevision,
		ExpectedDigest:      r.SettingsDigest,
		NextRevision:        child.ExpectedRevision,
		NextDigest:          strings.Repeat("b", 64),
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	original.Phase = journal.StoppedSettingsIntent
	update(original)
	original.SettingsAck = &journal.StopSettingsReceipt{
		EffectID:            r.SettingsEffectID,
		Revision:            child.ExpectedRevision,
		DocumentDigest:      original.SettingsIntent.NextDigest,
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	original.Phase = journal.StoppedSettingsAcknowledged
	update(original)
	original.Phase = journal.StopCleanupIntent
	update(original)
	original.CleanupAck = &journal.StopCleanupReceipt{
		EffectID:          r.CleanupEffectID,
		BackendGeneration: r.BackendGeneration,
		RuntimeID:         r.RuntimeID,
		Digest:            strings.Repeat("d", 64),
	}
	original.Phase = journal.StopCleanupAcknowledged
	update(original)
	original.Phase = journal.StopComplete
	update(original)
	return r
}

// A linked child an earlier version recorded keeps its parent and its fences.
func TestLinkedTransitionIsReadBackWithItsParentAndStillRestricts(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	child := linkedChildRequest(f)
	parent := completeLinkedStopFixture(t, f, child)
	before := f.store.stopLedgerDigest
	linked, link := linkTransition(t, f, child, parent.OperationID, journal.Intent)
	f.store = linked
	raw, err := f.store.disk.ReadJournal()
	if err != nil || !bytes.Contains(raw, []byte(`"schema":2`)) {
		t.Fatal("linked C4 is not of the strict schema 2", err)
	}
	reopened := restored(t, f)
	state, err := reopened.TransitionStatus(ctx)
	if err != nil || !state.Present || !state.Restricted || len(state.Journal.Entries) != 1 {
		t.Fatal("reopen lost the original C4 child", err)
	}
	if kept := state.Journal.Entries[0]; kept.Request != child || kept.Parent == nil || *kept.Parent != link {
		t.Fatal("restart lost the exact parent/certificate identity")
	}
	if reopened.stopLedgerDigest != before {
		t.Fatal("restart changed immutable parent receipt")
	}
	if _, err := reopened.Status(ctx); err == nil {
		t.Fatal("pending linked C4 child reactivated old approval")
	}
	if _, first, err := reopened.BeginStop(ctx, stopStoreRequest(f, 2)); err == nil || first {
		t.Fatal("new Stop admitted while original C4 child pending")
	}
}

// The Stop a recorded transition names as its parent is never given up.
func TestStopNamedByATransitionIsKept(t *testing.T) {
	f := fixtureState(t)
	child := linkedChildRequest(f)
	parent := completeLinkedStopFixture(t, f, child)
	if f.store.certifies(parent.OperationID) {
		t.Fatal("kept before any transition names it")
	}
	reopened, _ := linkTransition(t, f, child, parent.OperationID, journal.Intent)
	if !reopened.certifies(parent.OperationID) || reopened.certifies(child.OperationID) {
		t.Fatal("the parent of the recorded transition is not kept")
	}
}

// stopAt admits original Stop n and records it up to phase, with the receipts
// each phase holds. No native or Settings effect is asserted by it.
func stopAt(t *testing.T, f stateFixture, n int, phase journal.StopPhase) journal.StopRequest {
	t.Helper()
	ctx := context.Background()
	r := admittedStop(t, f, n)
	if phase == journal.StopRefusedBeforeDispatch {
		if err := refuseStop(ctx, f.store, r.OperationID); err != nil {
			t.Fatal(err)
		}
		return r
	}
	e, _ := f.store.stops.Find(r.OperationID)
	last := phase
	if phase == journal.StopUnresolved {
		last = journal.StopEffectIntent
	}
	next := strings.Repeat("f", 64)
	steps := []func(){
		func() { e.Phase = journal.StopEffectIntent },
		func() {
			e.Phase = journal.StopAcknowledged
			e.Closure = &journal.StopClosure{
				EffectID:            r.StopEffectID,
				BackendGeneration:   r.BackendGeneration,
				RuntimeID:           r.RuntimeID,
				LifecycleID:         r.BootUUID,
				StopRevision:        "1",
				PreparationRevision: "0",
				ClosureOperationID:  r.BootUUID,
				ClosureDigest:       next,
			}
		},
		func() {
			e.Phase = journal.StoppedSettingsIntent
			e.SettingsIntent = &journal.StopSettingsPlan{
				EffectID:            r.SettingsEffectID,
				ExpectedRevision:    r.ExpectedRevision,
				ExpectedDigest:      r.SettingsDigest,
				NextRevision:        "2",
				NextDigest:          next,
				ComputerGeneration:  r.ComputerGeneration,
				ConnectorGeneration: r.ConnectorGeneration,
				ConsentDigest:       r.ConsentDigest,
			}
		},
		func() {
			e.Phase = journal.StoppedSettingsAcknowledged
			e.SettingsAck = &journal.StopSettingsReceipt{
				EffectID:            r.SettingsEffectID,
				Revision:            "2",
				DocumentDigest:      next,
				ComputerGeneration:  r.ComputerGeneration,
				ConnectorGeneration: r.ConnectorGeneration,
				ConsentDigest:       r.ConsentDigest,
			}
		},
		func() { e.Phase = journal.StopCleanupIntent },
		func() {
			e.Phase = journal.StopCleanupAcknowledged
			e.CleanupAck = &journal.StopCleanupReceipt{
				EffectID:          r.CleanupEffectID,
				BackendGeneration: r.BackendGeneration,
				RuntimeID:         r.RuntimeID,
				Digest:            next,
			}
		},
		func() { e.Phase = journal.StopComplete },
	}
	advance := func() {
		t.Helper()
		if err := f.store.AdvanceStop(ctx, r.OperationID, e); err != nil {
			t.Fatal(e.Phase, err)
		}
	}
	for _, step := range steps {
		if e.Phase == last {
			break
		}
		step()
		advance()
	}
	if phase == journal.StopUnresolved {
		e.Phase, e.UnresolvedAt, e.Uncertainty = journal.StopUnresolved, journal.StopEffectIntent, "stop_unconfirmed"
		advance()
	}
	return r
}

// laidJournal is the files of a journal that has a witness of its first
// presence: its name, its witness with that content, and the private name of its
// first write.
type laidJournal struct {
	name    string
	witness string
	payload string
	first   string
}

var laidStop = laidJournal{stopLedgerName, stopWitnessName, stopWitnessPayload, stopFirstName}

func layWitness(t *testing.T, f stateFixture, w laidJournal) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, w.witness), []byte(w.payload), 0600); err != nil {
		t.Fatal(err)
	}
}

func layFirst(t *testing.T, f stateFixture, w laidJournal, raw []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, w.first), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

// A first write killed between its witness and its journal's name is finished
// by the next opening from its own bytes; anything else in that place leaves
// the orphan refused, and nothing is finished without the witness.
func TestAFirstWriteKilledAfterItsWitnessIsFinished(t *testing.T) {
	stops := func(t *testing.T, f stateFixture) []byte {
		t.Helper()
		_, raw, err := f.store.admission(stopStoreRequest(f, 1))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for name, entry := range map[string]struct {
		witnessed laidJournal
		bytes     func(*testing.T, stateFixture) []byte
	}{"stop": {laidStop, stops}} {
		for _, left := range []string{"whole", "cut short", "no witness"} {
			t.Run(name+", "+left, func(t *testing.T) {
				f := fixtureState(t)
				approve(t, f)
				w := entry.witnessed
				raw := entry.bytes(t, f)
				if left == "cut short" {
					raw = raw[:len(raw)/2]
				}
				if left != "no witness" {
					layWitness(t, f, w)
				}
				layFirst(t, f, w, raw)
				if err := f.store.Close(); err != nil {
					t.Fatal(err)
				}
				s, err := Open(f.root, testBinding, f.clock)
				if s != nil {
					t.Cleanup(func() {
						if err := s.Close(); err != nil {
							t.Error(err)
						}
					})
				}
				named, namedErr := os.ReadFile(filepath.Join(f.root, w.name))
				_, firstErr := os.Lstat(filepath.Join(f.root, w.first))
				switch left {
				case "whole":
					if err != nil || string(named) != string(raw) || !os.IsNotExist(firstErr) {
						t.Fatal("not finished", err, namedErr, firstErr)
					}
				case "cut short":
					if err == nil || !os.IsNotExist(namedErr) || firstErr != nil {
						t.Fatal("part of a journal took its name", err, namedErr, firstErr)
					}
				default:
					if err != nil || !os.IsNotExist(namedErr) || !os.IsNotExist(firstErr) {
						t.Fatal("a journal without its witness", err, namedErr, firstErr)
					}
				}
			})
		}
	}
}

// A first write that took its name while the folder was not confirmed may or may
// not stand: the opening says so, keeps the cause, and gives out no store.
func TestAFinishedFirstWriteWithoutItsFolderSyncIsUnknown(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	_, raw, err := f.store.admission(stopStoreRequest(f, 1))
	if err != nil {
		t.Fatal(err)
	}
	layWitness(t, f, laidStop)
	layFirst(t, f, laidStop, raw)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	named := filepath.Join(f.root, laidStop.name)
	operations := disk.Native()
	operations.SyncDirectory = func(fd int) error {
		if _, err := os.Lstat(named); err == nil {
			return unix.EIO
		}
		return unix.Fsync(fd)
	}
	s, err := openWithDisk(f.root, testBinding, f.clock, false, faulted(&operations))
	if s != nil {
		s.Close()
		t.Fatal("an unconfirmed ledger gave out a store")
	}
	if !fault.OutcomeUnknown(err) || !errors.Is(err, unix.EIO) {
		t.Fatal("the unknown outcome or its cause is lost", err)
	}
	if _, err := os.Lstat(named); err != nil {
		t.Fatal("the ledger did not take its name", err)
	}
}

// Bytes that could not have been a first write stand in for no lost journal.
func TestOnlyAFirstWriteIsFinished(t *testing.T) {
	for name, entry := range map[string]struct {
		witnessed laidJournal
		bytes     func(*testing.T, stateFixture) []byte
	}{
		"an empty stop ledger": {laidStop, func(t *testing.T, _ stateFixture) []byte {
			raw, err := document.EncodeStopLedger(testBinding, journal.StopLedger{Entries: []journal.StopEntry{}})
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}},
		"a stop past its admission": {laidStop, func(t *testing.T, f stateFixture) []byte {
			r := admittedStop(t, f, 1)
			entry, _ := f.store.stops.Find(r.OperationID)
			entry.Phase = journal.StopEffectIntent
			if err := f.store.AdvanceStop(context.Background(), r.OperationID, entry); err != nil {
				t.Fatal(err)
			}
			ledger := filepath.Join(f.root, stopLedgerName)
			raw, err := os.ReadFile(ledger)
			if err == nil {
				err = errors.Join(os.Remove(ledger), os.Remove(filepath.Join(f.root, stopWitnessName)))
			}
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			w := entry.witnessed
			raw := entry.bytes(t, f)
			layWitness(t, f, w)
			layFirst(t, f, w, raw)
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(f.root, testBinding, f.clock); err == nil {
				s.Close()
				t.Fatal("taken for a first write")
			}
			if _, err := os.Lstat(filepath.Join(f.root, w.name)); !os.IsNotExist(err) {
				t.Fatal("the bytes took the journal's name", err)
			}
		})
	}
}

func TestStopRestoreRequiresExactCurrentFileAndDirectorySync(t *testing.T) {
	for _, kind := range []string{"stop-file-sync", "stop-directory-sync"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			admittedStop(t, f, 1)
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			fileSyncs, directorySyncs := 0, 0
			factory := func(root string) (*disk.Disk, error) {
				operations := disk.Native()
				operations.SyncSnapshot = func(fd int) error {
					fileSyncs++
					if kind == "stop-file-sync" && fileSyncs == 2 {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				operations.SyncDirectory = func(fd int) error {
					directorySyncs++
					if kind == "stop-directory-sync" && directorySyncs == 2 {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				return disk.Open(context.Background(), root, operations)
			}
			reopened, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
			if reopened != nil {
				reopened.Close()
				t.Fatal("failed stop qualification returned usable authority")
			}
			if err == nil || fileSyncs < 1 || directorySyncs < 1 {
				t.Fatal("restore did not reject original stop durability fault", err)
			}
		})
	}
}

func TestStopWitnessAndLedgerHardlinksNeverQualify(t *testing.T) {
	for _, target := range []string{stopWitnessName, stopLedgerName} {
		t.Run(target, func(t *testing.T) {
			f := fixtureState(t)
			admittedStop(t, f, 1)
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.Join(f.root, target), filepath.Join(f.home, "alias")); err != nil {
				t.Fatal(err)
			}
			if restored, err := Open(f.root, testBinding, f.clock); err == nil {
				restored.Close()
				t.Fatal("a hardlinked protected custody record was accepted")
			}
		})
	}
}
