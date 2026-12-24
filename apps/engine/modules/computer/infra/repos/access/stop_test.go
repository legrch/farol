package access

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	stop "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"golang.org/x/sys/unix"
)

// These are disposable real-store/on-disk fixtures. They do not exercise the
// native lifecycle owner, TS Settings writer, IPC, Darwin, or production boot.
func stopStoreRequest(f stateFixture, n int) stop.StopRequest {
	id := func(offset int) string {
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", n*10+offset)
	}
	return stop.StopRequest{
		OperationID: id(1), RequestDigest: strings.Repeat("a", 64),
		CommandKind: "computer.update-access", CommandDigest: strings.Repeat("b", 64),
		Purpose: "workspace-change", ProfileID: testBinding.ProfileID,
		OwnerID: testBinding.OwnerID, ComputerID: testBinding.ComputerID,
		WorkspaceID: "work", Root: f.workspace, ConsentDigest: strings.Repeat("c", 64),
		ExpectedRevision: "1", ComputerGeneration: "3", ConnectorGeneration: "2",
		SettingsDigest: strings.Repeat("d", 64),
		BootUUID:       "22222222-2222-4222-8222-222222222222",
		HostLifetimeID: "host", BackendGeneration: "backend", RuntimeID: "runtime",
		BuildID:      strings.Repeat("e", 64),
		StopEffectID: id(2), SettingsEffectID: id(3), CleanupEffectID: id(4),
	}
}
func admittedStop(t *testing.T, f stateFixture, n int) stop.StopRequest {
	t.Helper()
	r := stopStoreRequest(f, n)
	e, admitted, err := f.store.BeginStop(context.Background(), r)
	if err != nil || !admitted || e.Phase != stop.StopAdmissionIntent || e.Request != r {
		t.Fatalf("original Stop admission unconfirmed: %v", err)
	}
	return r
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

func TestStopOriginalIntentBeforeEffectFencesCurrentAuthorityWithoutC4WAL(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r := admittedStop(t, f, 1)
	ctx := context.Background()
	// The refusal names the Stop, so that who was refused need not ask again,
	// when the Stop may be over.
	if _, err := f.store.Status(ctx); !errors.Is(err, stop.ErrStopPending) || failure.Of(err) != failure.Refused ||
		err.Error() != unavailable().Error() {
		t.Fatal("pending Stop without C4 WAL disclosed approval, or did not name itself", err)
	}
	// A publication asked now is refused before any write, and says so.
	if err := f.store.UpdateApproval(ctx, f.store.current.Revision, f.approval.Clone()); failure.Of(err) != failure.Refused || OutcomeUnknown(err) {
		t.Fatal("a refusal under a pending Stop reads as an unknown write", err)
	}
	c4, err := f.store.TransitionStatus(ctx)
	if err != nil || c4.Present || !c4.Restricted {
		t.Fatal("existing C4 status failed to reflect original prerequisite fence", err)
	}
	original, admitted, err := f.store.BeginStop(ctx, r)
	if err != nil || admitted || original.Phase != stop.StopAdmissionIntent {
		t.Fatal("duplicate granted another Stop", err)
	}
	second := stopStoreRequest(f, 2)
	if _, admitted, err = f.store.BeginStop(ctx, second); !errors.Is(err, stop.ErrStopPending) || admitted {
		t.Fatal("second parent crossed pending first Stop", err)
	}
	if _, admitted, err = f.store.BeginTransition(ctx, transitionIntent); err == nil || admitted {
		t.Fatal("unlinked C4 child crossed prerequisite admission")
	}
	lock, err := os.Stat(filepath.Join(f.root, lockName))
	if err != nil || lock.Size() != 0 {
		t.Fatal("C7 presence witness changed existing C4 one-byte lock format", err)
	}
}

func TestStopRestartWithLostStopAckNeverRedispatchesEvenWhenApprovalUnchanged(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r := admittedStop(t, f, 1)
	beforeDigest, beforeRevision := f.store.digest, f.store.current.Revision
	ctx := context.Background()
	entry, _ := f.store.stops.Find(r.OperationID)
	entry.Phase = stop.StopEffectIntent
	if err := f.store.AdvanceStop(ctx, r.OperationID, entry); err != nil {
		t.Fatal(err)
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(ctx)
	if err != nil || !state.Restricted || state.Delivery != "not_recorded" ||
		state.Ledger.Entries[0].Phase != stop.StopEffectIntent {
		t.Fatal("restart lost original one-shot Stop intent", err)
	}
	if reopened.digest != beforeDigest || reopened.current.Revision != beforeRevision {
		t.Fatal("ordinary approval changed when Stop ACK was lost")
	}
	if _, first, err := reopened.BeginStop(ctx, stopStoreRequest(f, 2)); err == nil || first {
		t.Fatal("restart permitted a new parent Stop")
	}
	prior, first, err := reopened.BeginStop(ctx, r)
	if err != nil || first || prior.Phase != stop.StopEffectIntent {
		t.Fatal("same UUID was not observation-only", err)
	}
	if _, err := reopened.Status(ctx); err == nil {
		t.Fatal("restart made pending Stop into authority")
	}
}

func TestStopFirstPresenceUnknownDoesNotPermitMissingLedgerAsFresh(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	original := stopStoreRequest(f, 1)
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	if _, first, err := f.store.BeginStop(ctx, original); err == nil || first || !OutcomeUnknown(err) || f.store.activeStopID != "" {
		t.Fatal("lost first witness minted an original Stop right", err)
	}
	if _, _, err := f.store.BeginStop(ctx, original); err == nil {
		t.Fatal("poisoned original retried witness/Stop")
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	// The witness may have its name, so the admission's bytes stayed: the next
	// opening names them, and the Stop restricts. No ledger is taken as fresh.
	reopened, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	})
	s, err := reopened.StopStatus(ctx)
	if err != nil || !s.Present || !s.Restricted || s.Ledger.Entries[0].Phase != stop.StopAdmissionIntent {
		t.Fatal("first witness without ledger restored as fresh profile", err)
	}
}

func TestStopFirstLedgerUnknownRetainsOriginalAfterRestart(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	calls := 0
	f.store.disk.syncDirectory = func(fd int) error {
		calls++
		if calls == 2 {
			return unix.EIO
		}
		return unix.Fsync(fd)
	}
	if _, first, err := f.store.BeginStop(ctx, stopStoreRequest(f, 1)); err == nil || first || !OutcomeUnknown(err) || f.store.activeStopID != "" {
		t.Fatal("lost first ledger confirmation minted Stop dispatch", err)
	}
	if calls != 2 {
		t.Fatal("fixture did not reach the ledger publication boundary", calls)
	}
	reopened := restored(t, f)
	s, err := reopened.StopStatus(ctx)
	if err != nil || !s.Restricted || !s.Present || s.Ledger.Entries[0].Phase != stop.StopAdmissionIntent {
		t.Fatal("qualified restart lost original uncertain admission", err)
	}
	if _, admitted, err := reopened.BeginStop(ctx, stopStoreRequest(f, 2)); err == nil || admitted {
		t.Fatal("second UUID admitted after unknown first ledger publication", err)
	}
}

func TestStopUpdateUnknownAfterRenameRemainsPendingThroughReopen(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	r := admittedStop(t, f, 1)
	e, _ := f.store.stops.Find(r.OperationID)
	e.Phase = stop.StopEffectIntent
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	if err := f.store.AdvanceStop(ctx, r.OperationID, e); !OutcomeUnknown(err) {
		t.Fatal("possible Stop intent rename was reclassified as safe", err)
	}
	if err := f.store.AdvanceStop(ctx, r.OperationID, e); err == nil {
		t.Fatal("original unknown update retried")
	}
	// The poisoned store still says why it refuses.
	if ledger, err := f.store.ObserveStopLedger(ctx); err == nil || !ledger.Pending() {
		t.Fatal("what was last known of the pending Stop is gone", ledger, err)
	}
	reopened := restored(t, f)
	s, err := reopened.StopStatus(ctx)
	if err != nil || !s.Restricted || s.Ledger.Entries[0].Phase != stop.StopEffectIntent {
		t.Fatal("visible rename was not retained as original pending custody", err)
	}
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
	raw, err := encodeStopLedger(testBinding, stop.StopLedger{Entries: []stop.StopEntry{}})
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

// A full ledger gives its oldest finished entry up to a successor: an owner
// reaches thirty-two changes without any crash.
func TestStopKnownPreDispatchRefusalAndBoundedTerminalSuccession(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	for n := 1; n <= stop.MaxStopEntries; n++ {
		r := admittedStop(t, f, n)
		if err := f.store.RefuseStopBeforeDispatch(ctx, r.OperationID); err != nil {
			t.Fatal(n, err)
		}
		s, err := f.store.StopStatus(ctx)
		if err != nil || s.Restricted || s.Ledger.Entries[n-1].Phase != stop.StopRefusedBeforeDispatch {
			t.Fatal(n, "known no-dispatch refusal stayed pending", err)
		}
		if _, err := f.store.Status(ctx); err != nil {
			t.Fatal(n, "ordinary next command was blocked", err)
		}
	}
	next := admittedStop(t, f, stop.MaxStopEntries+1)
	if err := f.store.RefuseStopBeforeDispatch(ctx, next.OperationID); err != nil {
		t.Fatal(err)
	}
	reopened := restored(t, f)
	s, err := reopened.StopStatus(ctx)
	if err != nil || s.Restricted || len(s.Ledger.Entries) != stop.MaxStopEntries ||
		s.Ledger.Entries[0].Request != stopStoreRequest(f, 2) || s.Ledger.Entries[stop.MaxStopEntries-1].Request != next {
		t.Fatal("the oldest entry alone did not go", err)
	}
}

// Each successor of a released entry takes its place: deaths fill no ledger.
func TestStopReleasedEntriesDoNotFillTheLedger(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	for n := 1; n <= stop.MaxStopEntries+2; n++ {
		admittedStop(t, f, n)
		f.store = restored(t, f)
		if held, err := f.store.SettleInheritedStop(ctx, true); err != nil || held {
			t.Fatal(n, held, err)
		}
	}
	s, err := f.store.StopStatus(ctx)
	if err != nil || s.Restricted || len(s.Ledger.Entries) != 1 || s.Ledger.Entries[0].Request != stopStoreRequest(f, stop.MaxStopEntries+2) {
		t.Fatal(err, len(s.Ledger.Entries))
	}
}

// A full journal whose oldest entry a transition names keeps it and gives up the
// next.
func TestStopFullLedgerKeepsTheNamedParentAndGivesUpTheNext(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	child := linkedChildRequest(f)
	parent := completeLinkedStopFixture(t, f, child)
	if _, _, err := f.store.BeginLinkedTransition(ctx, child, parent.OperationID, "legacy-confirm"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.CertifyTransition(ctx, child.OperationID, stop.Refused, transitionProof); err != nil {
		t.Fatal(err)
	}
	for n := 2; n <= stop.MaxStopEntries; n++ {
		if err := f.store.RefuseStopBeforeDispatch(ctx, admittedStop(t, f, n).OperationID); err != nil {
			t.Fatal(n, err)
		}
	}
	last := admittedStop(t, f, stop.MaxStopEntries+1)
	s, err := f.store.StopStatus(ctx)
	if err != nil || len(s.Ledger.Entries) != stop.MaxStopEntries || s.Ledger.Entries[0].Request != parent ||
		s.Ledger.Entries[1].Request != stopStoreRequest(f, 3) || s.Ledger.Entries[stop.MaxStopEntries-1].Request != last {
		t.Fatal("the second oldest entry alone did not go", err)
	}
}

// The owner's own start gives up the released entry; one that restricts stays,
// and the next lifetime reads no unfinished Stop.
func TestStopForgottenOnceTheOwnerConnected(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approve(t, f)
	admittedStop(t, f, 1)
	ledger := filepath.Join(f.root, stopLedgerName)
	before, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	f.store = restored(t, f)
	if err := f.store.ForgetReleasedStop(ctx); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(ledger); err != nil || !bytes.Equal(before, after) {
		t.Fatal("an entry that restricts was given up", err)
	}
	if held, err := f.store.SettleInheritedStop(ctx, true); err != nil || held {
		t.Fatal(held, err)
	}
	for range 2 {
		if err := f.store.ForgetReleasedStop(ctx); err != nil {
			t.Fatal(err)
		}
	}
	next := restored(t, f)
	s, err := next.StopStatus(ctx)
	if err != nil || s.Restricted || s.Ledger.Unfinished() || len(s.Ledger.Entries) != 0 {
		t.Fatal(s.Ledger.Entries, err)
	}
	if _, err := next.Status(ctx); err != nil {
		t.Fatal(err)
	}
	f.store = next
	admittedStop(t, f, 2)
}

func TestStopCompletedWithOriginalACKsCannotBeRecastAsChildAdmission(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	ctx := context.Background()
	// Simulate the protected original phase records only. No native/Settings
	// effect, real ACK or production linkage is asserted by this fixture.
	next, _ := f.store.stops.Find(r.OperationID)
	next.Phase = stop.StopComplete
	if err := f.store.AdvanceStop(ctx, r.OperationID, next); err == nil {
		t.Fatal("terminal certificate without effect ACKs was accepted")
	}
	if _, admitted, err := f.store.BeginTransition(ctx, transitionIntent); err == nil || admitted {
		t.Fatal("legacy C4 child bypassed original prerequisite")
	}
}

func TestStopConcurrentOriginalAdmissionHasOneWinningUUID(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	one, two := stopStoreRequest(f, 1), stopStoreRequest(f, 2)
	type outcome struct {
		id       string
		admitted bool
		err      error
	}
	result := make(chan outcome, 2)
	go func() {
		_, admitted, err := f.store.BeginStop(ctx, one)
		result <- outcome{one.OperationID, admitted, err}
	}()
	go func() {
		_, admitted, err := f.store.BeginStop(ctx, two)
		result <- outcome{two.OperationID, admitted, err}
	}()
	first, second := <-result, <-result
	if first.admitted == second.admitted || (first.admitted && first.err != nil) || (second.admitted && second.err != nil) {
		t.Fatalf("concurrent original claims were not exclusive: %+v %+v", first, second)
	}
	loser := first
	if first.admitted {
		loser = second
	}
	if !errors.Is(loser.err, stop.ErrStopPending) {
		t.Fatal("loser did not observe pending original custody", loser.err)
	}
	s, err := f.store.StopStatus(ctx)
	if err != nil || !s.Restricted || len(s.Ledger.Entries) != 1 {
		t.Fatal("concurrent admission created multiple original effects", err)
	}
}

func TestStopLedgerReadbackDetectsReplacedProtectedBytesBeforeDisclosure(t *testing.T) {
	f := fixtureState(t)
	admittedStop(t, f, 1)
	file := filepath.Join(f.root, stopLedgerName)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(raw, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.StopStatus(context.Background()); err == nil {
		t.Fatal("cached original disclosure bypassed changed protected bytes")
	}
	if _, _, err := f.store.BeginStop(context.Background(), stopStoreRequest(f, 2)); err == nil {
		t.Fatal("poisoned owner performed new admission")
	}
}

func TestStopRestrictedReportsAPendingOriginalStop(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	if restricted, err := f.store.StopRestricted(ctx); err != nil || restricted {
		t.Fatal("fresh Store reported a pending Stop", restricted, err)
	}
	approve(t, f)
	admittedStop(t, f, 1)
	if restricted, err := f.store.StopRestricted(ctx); err != nil || !restricted {
		t.Fatal("pending original Stop was not reported", restricted, err)
	}
}

// Real protected Store publications and reopen, but effect ACKs here are
// synthetic: native Go connector, lifecycle and ProductSettings owners are NOT
// invoked. These tests cannot qualify installed continuity or different-boot
// recovery. The C4 linkage is the only consumption publication.
func linkedChildRequest(f stateFixture) stop.Request {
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

func completeLinkedStopFixture(t *testing.T, f stateFixture, child stop.Request) stop.StopRequest {
	t.Helper()
	// C4 admission now requires an actual current qualified Go approval,
	// independently of the historical ProductSettings ACK. This fixture
	// creates one before C7 original Stop custody is admitted.
	approve(t, f)
	r := stopStoreRequest(f, 1)
	r.CommandKind = "computer.confirm-workspace"
	r.ChildOperationID = child.OperationID
	r.ChildMode = "legacy-confirm"
	stable, err := stableChildIntentDigest(child, r.ChildMode)
	if err != nil {
		t.Fatal(err)
	}
	r.ChildIntentDigest = stable
	r.ConsentDigest = child.ConsentDigest
	ctx := context.Background()
	original, admitted, err := f.store.BeginStop(ctx, r)
	if err != nil || !admitted {
		t.Fatal("original admission before synthetic Stop", err)
	}
	update := func(next stop.StopEntry) {
		t.Helper()
		if err := f.store.AdvanceStop(ctx, r.OperationID, next); err != nil {
			t.Fatal("original phase", next.Phase, err)
		}
	}
	original.Phase = stop.StopEffectIntent
	update(original)
	original.Closure = &stop.StopClosure{
		EffectID: r.StopEffectID, BackendGeneration: r.BackendGeneration,
		RuntimeID:    r.RuntimeID,
		LifecycleID:  "77777777-7777-4777-8777-777777777777",
		StopRevision: "1", PreparationRevision: "0",
		ClosureOperationID: "88888888-8888-4888-8888-888888888888",
		ClosureDigest:      strings.Repeat("a", 64),
	}
	original.Phase = stop.StopAcknowledged
	update(original)
	original.SettingsIntent = &stop.StopSettingsPlan{
		EffectID: r.SettingsEffectID, ExpectedRevision: r.ExpectedRevision,
		ExpectedDigest: r.SettingsDigest, NextRevision: child.ExpectedRevision,
		NextDigest:          strings.Repeat("b", 64),
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	original.Phase = stop.StoppedSettingsIntent
	update(original)
	original.SettingsAck = &stop.StopSettingsReceipt{
		EffectID: r.SettingsEffectID, Revision: child.ExpectedRevision,
		DocumentDigest:      original.SettingsIntent.NextDigest,
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	original.Phase = stop.StoppedSettingsAcknowledged
	update(original)
	original.Phase = stop.StopCleanupIntent
	update(original)
	original.CleanupAck = &stop.StopCleanupReceipt{
		EffectID: r.CleanupEffectID, BackendGeneration: r.BackendGeneration,
		RuntimeID: r.RuntimeID, Digest: strings.Repeat("d", 64),
	}
	original.Phase = stop.StopCleanupAcknowledged
	update(original)
	original.Phase = stop.StopComplete
	update(original)
	return r
}

func TestOriginalCertificateConsumedByOneSchemaTwoC4Publication(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	child := linkedChildRequest(f)
	parent := completeLinkedStopFixture(t, f, child)
	before := f.store.stopLedgerDigest
	admitted, first, err := f.store.BeginLinkedTransition(ctx, child, parent.OperationID, "legacy-confirm")
	if err != nil || !first || admitted.Parent == nil ||
		admitted.Parent.ParentOperationID != parent.OperationID ||
		admitted.Parent.Mode != "legacy-confirm" ||
		admitted.Parent.ChildIntentDigest != parent.ChildIntentDigest ||
		admitted.Parent.FullRequestDigest != child.RequestDigest {
		t.Fatal("single C4 publication lost exact parent/certificate identity", err)
	}
	if f.store.stopLedgerDigest != before {
		t.Fatal("child admission wrote a competing parent-consumed flag")
	}
	raw, err := f.store.disk.readJournal()
	if err != nil || !bytes.Contains(raw, []byte(`"schema":2`)) {
		t.Fatal("linked C4 was not written with the strict schema-2 reader", err)
	}
	reopened := restored(t, f)
	prior, again, err := reopened.BeginLinkedTransition(ctx, child, parent.OperationID, "legacy-confirm")
	if err != nil || again || prior.Parent == nil || *prior.Parent != *admitted.Parent {
		t.Fatal("restart redispatched admitted child or lost parent linkage", err)
	}
	if reopened.stopLedgerDigest != before {
		t.Fatal("restart changed immutable parent receipt")
	}
	if _, err := reopened.Status(ctx); err == nil {
		t.Fatal("pending linked C4 child reactivated old approval")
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
	if _, _, err := f.store.BeginLinkedTransition(context.Background(), child, parent.OperationID, "legacy-confirm"); err != nil {
		t.Fatal(err)
	}
	reopened := restored(t, f)
	if !reopened.certifies(parent.OperationID) || reopened.certifies(child.OperationID) {
		t.Fatal("the parent of the recorded transition is not kept")
	}
}

func TestOriginalChildStableScopeRejectsDifferentModeRootConsentAndUUID(t *testing.T) {
	f := fixtureState(t)
	child := linkedChildRequest(f)
	parent := completeLinkedStopFixture(t, f, child)
	cases := []struct {
		name   string
		mutate func(*stop.Request)
		mode   string
	}{
		{"wrong-mode", func(*stop.Request) {}, "enrolled-rebind"},
		{"wrong-child", func(r *stop.Request) { r.OperationID = "99999999-9999-4999-8999-999999999999" }, "legacy-confirm"},
		{"wrong-root", func(r *stop.Request) { r.Root = f.home }, "legacy-confirm"},
		{"wrong-workspace", func(r *stop.Request) { r.WorkspaceID = "different" }, "legacy-confirm"},
		{"wrong-consent", func(r *stop.Request) { r.ConsentDigest = strings.Repeat("e", 64) }, "legacy-confirm"},
		{"wrong-boot", func(r *stop.Request) { r.BootUUID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" }, "legacy-confirm"},
		{"wrong-revision", func(r *stop.Request) { r.ExpectedRevision = "3" }, "legacy-confirm"},
		{"wrong-generation", func(r *stop.Request) { r.ExpectedGeneration = "4" }, "legacy-confirm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			selected := child
			tc.mutate(&selected)
			if _, admitted, err := f.store.BeginLinkedTransition(context.Background(), selected, parent.OperationID, tc.mode); err == nil || admitted {
				t.Fatal("changed child admitted with historical original certificate")
			}
		})
	}
	if !f.store.stops.Valid() || f.store.journalPresent {
		t.Fatal("refused child corrupted retained original or created C4 WAL")
	}
}

func TestSingleC4FirstPublicationUnknownNeverPermitsNewChildOrStop(t *testing.T) {
	f := fixtureState(t)
	child := linkedChildRequest(f)
	parent := completeLinkedStopFixture(t, f, child)
	before := f.store.stopLedgerDigest
	ctx := context.Background()
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	_, first, err := f.store.BeginLinkedTransition(ctx, child, parent.OperationID, "legacy-confirm")
	if first || !OutcomeUnknown(err) {
		t.Fatal("unknown first C4 publication became admitted work", err)
	}
	if f.store.stopLedgerDigest != before {
		t.Fatal("failed C4 consumed parent in separate file")
	}
	if _, again, err := f.store.BeginLinkedTransition(ctx, child, parent.OperationID, "legacy-confirm"); err == nil || again {
		t.Fatal("poisoned owner retried uncertain C4")
	}
	reopened := restored(t, f)
	state, err := reopened.TransitionStatus(ctx)
	if err != nil || !state.Present || !state.Restricted {
		t.Fatal("reopen lost possibly published original C4 child", err)
	}
	if _, first, err := reopened.BeginStop(ctx, stopStoreRequest(f, 2)); err == nil || first {
		t.Fatal("new Stop admitted while original C4 child pending")
	}
	// Exact same-child observation is not another effect admission.
	prior, first, err := reopened.BeginLinkedTransition(ctx, child, parent.OperationID, "legacy-confirm")
	if err != nil || first || prior.Request.OperationID != child.OperationID {
		t.Fatal("reopen attempted a second C4 child publication", err)
	}
}

func TestLinkedChildCannotReuseCertificateForSecondOriginal(t *testing.T) {
	f := fixtureState(t)
	child := linkedChildRequest(f)
	parent := completeLinkedStopFixture(t, f, child)
	ctx := context.Background()
	if _, admitted, err := f.store.BeginLinkedTransition(ctx, child, parent.OperationID, "legacy-confirm"); err != nil || !admitted {
		t.Fatal("expected one original linked child", err)
	}
	other := child
	other.OperationID = "99999999-9999-4999-8999-999999999999"
	other.RequestDigest = strings.Repeat("1", 64)
	if _, admitted, err := f.store.BeginLinkedTransition(ctx, other, parent.OperationID, "legacy-confirm"); err == nil || admitted {
		t.Fatal("same certificate consumed by another child")
	}
	if _, admitted, err := f.store.BeginTransition(ctx, other); err == nil || admitted {
		t.Fatal("legacy unlinked C4 path bypassed linked consumption")
	}
}

func TestOriginalLinkedChildNeedsFreshCurrentGoApprovalAfterStoppedSettings(t *testing.T) {
	for _, kind := range []string{"approval-revoked", "approval-expired"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			child := linkedChildRequest(f)
			parent := completeLinkedStopFixture(t, f, child)
			ctx := context.Background()
			switch kind {
			case "approval-revoked":
				if err := f.store.RevokeApproval(ctx, f.store.current.Revision); err != nil {
					t.Fatal(err)
				}
			case "approval-expired":
				f.clock.ms.Add((2 * time.Hour).Milliseconds())
			}
			if _, admitted, err := f.store.BeginLinkedTransition(ctx, child, parent.OperationID, "legacy-confirm"); err == nil || admitted {
				t.Fatal("historical certificate overrode current owner policy")
			}
			if f.store.journalPresent || !f.store.stops.Valid() {
				t.Fatal("policy refusal published child or discarded original receipts")
			}
		})
	}
}

// These real-Store fixtures prove runtime ownership without replaying a native
// Stop, Settings publication, or RPC. They do not qualify the production route.
func TestStopReopenedOriginalCannotAdvanceOrRefuseWithIdenticalApprovalBytes(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r := admittedStop(t, f, 1)
	originalDigest, originalRevision := f.store.digest, f.store.current.Revision
	reopened := restored(t, f)
	if f.store.activeStopID != "" {
		t.Fatal("retired Store retained an original lifetime right")
	}
	ctx := context.Background()
	if reopened.activeStopID != "" {
		t.Fatal("restoration minted original effect rights")
	}
	observed, first, err := reopened.BeginStop(ctx, r)
	if err != nil || first || observed.Phase != stop.StopAdmissionIntent ||
		reopened.activeStopID != "" {
		t.Fatal("same UUID observation minted a dispatch right", err)
	}
	original := observed.Clone()
	original.Phase = stop.StopEffectIntent
	if err := reopened.AdvanceStop(ctx, r.OperationID, original); !errors.Is(err, stop.ErrStopRefused) {
		t.Fatal("reopened owner advanced original Stop", err)
	}
	if err := reopened.RefuseStopBeforeDispatch(ctx, r.OperationID); !errors.Is(err, stop.ErrStopRefused) {
		t.Fatal("reopened owner fabricated no-dispatch proof", err)
	}
	if reopened.digest != originalDigest || reopened.current.Revision != originalRevision {
		t.Fatal("original approval changed instead of retaining custody")
	}
	state, err := reopened.StopStatus(ctx)
	if err != nil || !state.Restricted || len(state.Ledger.Entries) != 1 ||
		state.Ledger.Entries[0].Phase != stop.StopAdmissionIntent {
		t.Fatal("restored admission was lost after refused advancement", err)
	}
	if _, nextFirst, err := reopened.BeginStop(ctx, stopStoreRequest(f, 2)); !errors.Is(err, stop.ErrStopPending) || nextFirst {
		t.Fatal("new original admitted despite retained pending custody", err)
	}
}

func TestStopOnlyFreshFirstBeginGrantsRuntimeRightAndTerminalReleasesIt(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	r := admittedStop(t, f, 1)
	if f.store.activeStopID != r.OperationID {
		t.Fatal("confirmed first admission lacked original runtime right")
	}
	prior, first, err := f.store.BeginStop(ctx, r)
	if err != nil || first || prior.Phase != stop.StopAdmissionIntent ||
		f.store.activeStopID != r.OperationID {
		t.Fatal("repeat did not remain observation-only", err)
	}
	foreign := stopStoreRequest(f, 2)
	nextForeign := stop.StopEntry{Request: foreign, Phase: stop.StopEffectIntent}
	if err := f.store.AdvanceStop(ctx, foreign.OperationID, nextForeign); !errors.Is(err, stop.ErrStopRefused) {
		t.Fatal("foreign UUID advanced original lifetime", err)
	}
	if err := f.store.RefuseStopBeforeDispatch(ctx, foreign.OperationID); !errors.Is(err, stop.ErrStopRefused) {
		t.Fatal("foreign UUID supplied no-dispatch evidence", err)
	}
	if err := f.store.RefuseStopBeforeDispatch(ctx, r.OperationID); err != nil {
		t.Fatal("fresh original could not make known no-dispatch refusal", err)
	}
	if f.store.activeStopID != "" {
		t.Fatal("known-terminal refusal left an effect right")
	}
	seen, first, err := f.store.BeginStop(ctx, r)
	if err != nil || first || seen.Phase != stop.StopRefusedBeforeDispatch ||
		f.store.activeStopID != "" {
		t.Fatal("observing terminal history regenerated original runtime right", err)
	}
	fresh, first, err := f.store.BeginStop(ctx, foreign)
	if err != nil || !first || fresh.Phase != stop.StopAdmissionIntent ||
		f.store.activeStopID != foreign.OperationID {
		t.Fatal("known terminal did not permit an independent fresh parent", err)
	}
	if err := f.store.RefuseStopBeforeDispatch(ctx, r.OperationID); !errors.Is(err, stop.ErrStopRefused) {
		t.Fatal("retired parent regained prior dispatch rights", err)
	}
	if err := f.store.RefuseStopBeforeDispatch(ctx, foreign.OperationID); err != nil ||
		f.store.activeStopID != "" {
		t.Fatal("second original did not settle its runtime right", err)
	}
}

func TestStopCancelledAdvanceBeforePublicationRevokesOriginalRuntimeRight(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	entry, _ := f.store.stops.Find(r.OperationID)
	entry.Phase = stop.StopEffectIntent
	if err := f.store.AdvanceStop(ctx, r.OperationID, entry); err == nil {
		t.Fatal("cancelled phase call was accepted")
	}
	if f.store.activeStopID != "" || !f.store.poisoned {
		t.Fatal("cancelled original retained transient effect rights")
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(context.Background())
	if err != nil || !state.Restricted ||
		state.Ledger.Entries[0].Phase != stop.StopAdmissionIntent ||
		reopened.activeStopID != "" {
		t.Fatal("cancellation became replayable after restart", err)
	}
	if err := reopened.AdvanceStop(context.Background(), r.OperationID, entry); !errors.Is(err, stop.ErrStopRefused) {
		t.Fatal("reopened cancelled parent advanced its old intent", err)
	}
}

func TestStopLateCancellationAfterPhasePublicationRevokesRightAndPreservesOriginal(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.store.disk.syncDirectory = func(fd int) error {
		if err := unix.Fsync(fd); err != nil {
			return err
		}
		cancel() // the original phase can become visible, but not a new permit
		return nil
	}
	entry, _ := f.store.stops.Find(r.OperationID)
	entry.Phase = stop.StopEffectIntent
	if err := f.store.AdvanceStop(ctx, r.OperationID, entry); !errors.Is(err, stop.ErrStopUnknown) {
		t.Fatal("late cancellation after original publication did not return unknown", err)
	}
	if f.store.activeStopID != "" || !f.store.poisoned {
		t.Fatal("late cancellation retained a usable runtime right")
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(context.Background())
	if err != nil || !state.Restricted ||
		state.Ledger.Entries[0].Phase != stop.StopEffectIntent ||
		reopened.activeStopID != "" {
		t.Fatal("restart failed to retain the original effect intent", err)
	}
	if err := reopened.AdvanceStop(context.Background(), r.OperationID, entry); !errors.Is(err, stop.ErrStopRefused) {
		t.Fatal("late-cancelled original was dispatched twice after reopen", err)
	}
	if _, first, err := reopened.BeginStop(context.Background(), r); err != nil || first {
		t.Fatal("observing cancelled original generated a new first permit", err)
	}
}

func TestStopUnknownPublicationRevokesRightWithoutReplayingAfterReopen(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	entry, _ := f.store.stops.Find(r.OperationID)
	entry.Phase = stop.StopEffectIntent
	if err := f.store.AdvanceStop(context.Background(), r.OperationID, entry); !OutcomeUnknown(err) {
		t.Fatal("possibly published original intent was not outcome-unknown", err)
	}
	if f.store.activeStopID != "" || !f.store.poisoned {
		t.Fatal("unknown persistence left a runtime dispatch right")
	}
	if err := f.store.AdvanceStop(context.Background(), r.OperationID, entry); err == nil {
		t.Fatal("unknown original was replayed in poisoned lifetime")
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(context.Background())
	if err != nil || !state.Restricted ||
		state.Ledger.Entries[0].Phase != stop.StopEffectIntent ||
		reopened.activeStopID != "" {
		t.Fatal("reopen lost unknown original phase", err)
	}
	if err := reopened.RefuseStopBeforeDispatch(context.Background(), r.OperationID); !errors.Is(err, stop.ErrStopRefused) {
		t.Fatal("recovered uncertain Stop invented pre-dispatch refusal", err)
	}
}

func TestStopUnknownRefusalPublicationCannotRegrantOriginalRight(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	if err := f.store.RefuseStopBeforeDispatch(context.Background(), r.OperationID); !OutcomeUnknown(err) {
		t.Fatal("unconfirmed refusal publication was not unknown", err)
	}
	if f.store.activeStopID != "" || !f.store.poisoned {
		t.Fatal("unknown refusal retained the effect right")
	}
	if err := f.store.RefuseStopBeforeDispatch(context.Background(), r.OperationID); err == nil {
		t.Fatal("original refused again after uncertain publication")
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(context.Background())
	if err != nil || state.Ledger.Entries[0].Phase != stop.StopRefusedBeforeDispatch ||
		reopened.activeStopID != "" {
		t.Fatal("restarted owner lost original known no-effect terminal bytes", err)
	}
	observed, first, err := reopened.BeginStop(context.Background(), r)
	if err != nil || first || observed.Phase != stop.StopRefusedBeforeDispatch ||
		reopened.activeStopID != "" {
		t.Fatal("a previously refused parent acquired a new runtime right", err)
	}
}

// stopAt admits original Stop n and records it up to phase, with the receipts
// each phase holds. No native or Settings effect is asserted by it.
func stopAt(t *testing.T, f stateFixture, n int, phase stop.StopPhase) stop.StopRequest {
	t.Helper()
	ctx := context.Background()
	r := admittedStop(t, f, n)
	if phase == stop.StopRefusedBeforeDispatch {
		if err := f.store.RefuseStopBeforeDispatch(ctx, r.OperationID); err != nil {
			t.Fatal(err)
		}
		return r
	}
	e, _ := f.store.stops.Find(r.OperationID)
	last := phase
	if phase == stop.StopUnresolved {
		last = stop.StopEffectIntent
	}
	next := strings.Repeat("f", 64)
	steps := []func(){
		func() { e.Phase = stop.StopEffectIntent },
		func() {
			e.Phase = stop.StopAcknowledged
			e.Closure = &stop.StopClosure{EffectID: r.StopEffectID, BackendGeneration: r.BackendGeneration, RuntimeID: r.RuntimeID,
				LifecycleID: r.BootUUID, StopRevision: "1", PreparationRevision: "0", ClosureOperationID: r.BootUUID, ClosureDigest: next}
		},
		func() {
			e.Phase = stop.StoppedSettingsIntent
			e.SettingsIntent = &stop.StopSettingsPlan{EffectID: r.SettingsEffectID, ExpectedRevision: r.ExpectedRevision, ExpectedDigest: r.SettingsDigest,
				NextRevision: "2", NextDigest: next, ComputerGeneration: r.ComputerGeneration, ConnectorGeneration: r.ConnectorGeneration, ConsentDigest: r.ConsentDigest}
		},
		func() {
			e.Phase = stop.StoppedSettingsAcknowledged
			e.SettingsAck = &stop.StopSettingsReceipt{EffectID: r.SettingsEffectID, Revision: "2", DocumentDigest: next,
				ComputerGeneration: r.ComputerGeneration, ConnectorGeneration: r.ConnectorGeneration, ConsentDigest: r.ConsentDigest}
		},
		func() { e.Phase = stop.StopCleanupIntent },
		func() {
			e.Phase = stop.StopCleanupAcknowledged
			e.CleanupAck = &stop.StopCleanupReceipt{EffectID: r.CleanupEffectID, BackendGeneration: r.BackendGeneration, RuntimeID: r.RuntimeID, Digest: next}
		},
		func() { e.Phase = stop.StopComplete },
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
	if phase == stop.StopUnresolved {
		e.Phase, e.UnresolvedAt, e.Uncertainty = stop.StopUnresolved, stop.StopEffectIntent, "stop_unconfirmed"
		advance()
	}
	return r
}

// Every phase an interrupted Stop can be left in. It restricts its own lifetime
// whatever is claimed, and a later one until a fresh start has proven it over.
// Releasing writes nothing, acknowledges nothing and permits nothing again.
func TestStopOfAnEarlierLifetimeBindsNoProvenFreshStart(t *testing.T) {
	for _, phase := range []stop.StopPhase{
		stop.StopAdmissionIntent, stop.StopEffectIntent, stop.StopAcknowledged, stop.StoppedSettingsIntent,
		stop.StoppedSettingsAcknowledged, stop.StopCleanupIntent, stop.StopCleanupAcknowledged, stop.StopUnresolved,
	} {
		t.Run(string(phase), func(t *testing.T) {
			ctx := context.Background()
			f := fixtureState(t)
			approve(t, f)
			r := stopAt(t, f, 1, phase)
			if held, err := f.store.SettleInheritedStop(ctx, true); err != nil || !held {
				t.Fatal("a lifetime released its own Stop", held, err)
			}
			store := restored(t, f)
			ledger := filepath.Join(f.root, stopLedgerName)
			before, err := os.ReadFile(ledger)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Status(ctx); err == nil {
				t.Fatal("a later lifetime passed an unproven Stop")
			}
			if held, err := store.SettleInheritedStop(ctx, false); err != nil || !held {
				t.Fatal("released without a proof", held, err)
			}
			if held, err := store.SettleInheritedStop(ctx, true); err != nil || held {
				t.Fatal("a proven fresh start stayed bound", held, err)
			}
			if _, err := store.Status(ctx); err != nil {
				t.Fatal(err)
			}
			if after, err := os.ReadFile(ledger); err != nil || !bytes.Equal(before, after) {
				t.Fatal("releasing wrote the ledger", err)
			}
			entry, err := store.ObserveOriginalStop(ctx, r.OperationID)
			if err != nil || entry.Phase != phase {
				t.Fatal("the entry changed", entry.Phase, err)
			}
			if _, err := entry.Certificate(); err == nil {
				t.Fatal("a released Stop became a certificate")
			}
			if err := store.RefuseStopBeforeDispatch(ctx, r.OperationID); err == nil {
				t.Fatal("a released Stop was classified afresh")
			}
			if _, first, err := store.BeginStop(ctx, r); err != nil || first {
				t.Fatal("a released Stop was admitted again", err)
			}
			// A successor binds as any Stop does and takes the released one's
			// place, in the write that admits it.
			f.store = store
			second := admittedStop(t, f, 2)
			status, err := store.StopStatus(ctx)
			if err != nil || !status.Restricted || len(status.Ledger.Entries) != 1 || status.Ledger.Entries[0].Request != second {
				t.Fatal("successor", status, err)
			}
			if _, err := store.Status(ctx); err == nil {
				t.Fatal("the successor restricts nothing")
			}
			// The next lifetime reads it alone.
			next := restored(t, f)
			if held, err := next.SettleInheritedStop(ctx, true); err != nil || held {
				t.Fatal(held, err)
			}
		})
	}
}

// Damaged custody is refused as before: nothing releases what cannot be read.
func TestStopReleaseRefusesDamagedCustody(t *testing.T) {
	ctx := context.Background()
	f := fixtureState(t)
	approve(t, f)
	stopAt(t, f, 1, stop.StopEffectIntent)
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
