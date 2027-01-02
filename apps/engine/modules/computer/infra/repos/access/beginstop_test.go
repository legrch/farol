package access

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/pkg/descriptor"
)

// A failure that is reported once the witness may have its name keeps the only
// good bytes: the answer is unknown, and the next opening names them.
func TestAFailureAfterTheWitnessKeepsTheFirstWrite(t *testing.T) {
	ctx := context.Background()
	for name, entry := range map[string]struct {
		witnessed laidJournal
		write     func(stateFixture) error
		stands    func(*Repo) bool
	}{
		"stop": {
			laidStop,
			func(f stateFixture) error {
				_, _, err := f.store.BeginStop(ctx, stopStoreRequest(f, 1))
				return err
			},
			func(s *Repo) bool {
				status, err := s.StopStatus(ctx)
				return err == nil && status.Restricted && len(status.Ledger.Entries) == 1
			},
		},
	} {
		for _, point := range []string{"the witness's rename", "the witness's durability", "the journal's name"} {
			t.Run(name+", "+point, func(t *testing.T) {
				f := fixtureState(t)
				approve(t, f)
				w := entry.witnessed
				blocked := filepath.Join(f.root, w.name)
				// A rename that took effect and reported a failure all the same.
				if point == "the witness's rename" {
					f.faults.PublishMark = func(dir int, temporary, name string) error {
						if err := descriptor.RenameNew(dir, temporary, name); err != nil {
							return err
						}
						return unix.EIO
					}
				}
				// The first directory sync is the witness's.
				f.faults.SyncDirectory = func(fd int) error {
					if point == "the witness's durability" {
						return unix.EIO
					}
					// The journal's name is taken before the bytes can have it.
					if err := os.Mkdir(blocked, 0o700); err != nil {
						return err
					}
					return unix.Fsync(fd)
				}
				if err := entry.write(f); !fault.OutcomeUnknown(err) {
					t.Fatal("not unknown", err)
				}
				if err := entry.write(f); err == nil {
					t.Fatal("written again after an unknown outcome")
				}
				if _, err := os.Lstat(filepath.Join(f.root, w.first)); err != nil {
					t.Fatal("the bytes are gone", err)
				}
				if point == "the journal's name" {
					if err := os.Remove(blocked); err != nil {
						t.Fatal(err)
					}
				}
				if s := restored(t, f); !entry.stands(s) {
					t.Fatal("the first write does not stand")
				}
			})
		}
	}
}

// The receipts in this test are controlled Go fixtures, not actual native or
// ProductSettings effects. It checks protected phase publication and retention.
func TestStopFullKnownPhaseHistoryRestoresAndAllowsOrdinaryNextParent(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	r := admittedStop(t, f, 1)
	entry, _ := f.store.stops.Find(r.OperationID)
	advance := func(phase journal.StopPhase) {
		t.Helper()
		entry.Phase = phase
		if err := f.store.AdvanceStop(ctx, r.OperationID, entry); err != nil {
			t.Fatal(phase, err)
		}
	}
	advance(journal.StopEffectIntent)
	entry.Closure = &journal.StopClosure{
		EffectID:            r.StopEffectID,
		BackendGeneration:   r.BackendGeneration,
		RuntimeID:           r.RuntimeID,
		LifecycleID:         "33333333-3333-4333-8333-333333333333",
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  "44444444-4444-4444-8444-444444444444",
		ClosureDigest:       strings.Repeat("f", 64),
	}
	advance(journal.StopAcknowledged)
	entry.SettingsIntent = &journal.StopSettingsPlan{
		EffectID:            r.SettingsEffectID,
		ExpectedRevision:    r.ExpectedRevision,
		ExpectedDigest:      r.SettingsDigest,
		NextRevision:        "2",
		NextDigest:          strings.Repeat("1", 64),
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	advance(journal.StoppedSettingsIntent)
	entry.SettingsAck = &journal.StopSettingsReceipt{
		EffectID:            r.SettingsEffectID,
		Revision:            "2",
		DocumentDigest:      strings.Repeat("1", 64),
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	advance(journal.StoppedSettingsAcknowledged)
	advance(journal.StopCleanupIntent)
	entry.CleanupAck = &journal.StopCleanupReceipt{
		EffectID:          r.CleanupEffectID,
		BackendGeneration: r.BackendGeneration,
		RuntimeID:         r.RuntimeID,
		Digest:            strings.Repeat("2", 64),
	}
	advance(journal.StopCleanupAcknowledged)
	advance(journal.StopComplete)
	if f.store.activeStopID != "" {
		t.Fatal("known complete chain retained native Stop advancement rights")
	}
	s, err := f.store.StopStatus(ctx)
	if err != nil || s.Restricted || s.Delivery != "not_recorded" {
		t.Fatal("complete historical record was not settled custody", err)
	}
	kept := s.Ledger.Entries[0]
	if !kept.Valid() || kept.Phase != journal.StopComplete || kept.Request != r ||
		*kept.Closure != *entry.Closure ||
		*kept.SettingsAck != *entry.SettingsAck ||
		*kept.CleanupAck != *entry.CleanupAck {
		t.Fatal("original receipts were not retained", kept)
	}
	next := stopStoreRequest(f, 2)
	if _, first, err := f.store.BeginStop(ctx, next); err != nil || !first ||
		f.store.activeStopID != next.OperationID {
		t.Fatal("known-terminal record permanently blocked an ordinary next command", err)
	}
	reopened := restored(t, f)
	s, err = reopened.StopStatus(ctx)
	if err != nil || reopened.activeStopID != "" || !s.Restricted || len(s.Ledger.Entries) != 2 ||
		s.Ledger.Entries[0].Phase != journal.StopComplete || s.Ledger.Entries[1].Phase != journal.StopAdmissionIntent {
		t.Fatal("reopen lost terminal history or pending next operation", err)
	}
}

func TestStopLateContextCancellationAfterDurableAdmissionNeverGivesDispatch(t *testing.T) {
	f := fixtureState(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	syncs := 0
	f.faults.SyncDirectory = func(fd int) error {
		syncs++
		if err := unix.Fsync(fd); err != nil {
			return err
		}
		if syncs == 2 {
			cancel() // first witness is durable; original ledger now exists
		}
		return nil
	}
	_, allowed, err := f.store.BeginStop(ctx, stopStoreRequest(f, 1))
	if allowed || f.store.activeStopID != "" || !errors.Is(err, domain.ErrStopUnknown) || syncs < 2 {
		t.Fatal("late cancellation returned an original Stop effect permit", err)
	}
	if _, _, err := f.store.BeginStop(context.Background(), stopStoreRequest(f, 1)); err == nil {
		t.Fatal("poisoned original retried after cancellation")
	}
	reopened := restored(t, f)
	status, err := reopened.StopStatus(context.Background())
	if err != nil || !status.Restricted || status.Ledger.Entries[0].Phase != journal.StopAdmissionIntent {
		t.Fatal("late cancelled admission lost restrictive custody", err)
	}
}

func TestStopAdmissionReservesCompletionBeforePublishing(t *testing.T) {
	f := fixtureState(t)
	next := stopStoreRequest(f, 31)
	history := journal.StopLedger{Entries: []journal.StopEntry{}}
	for n := 1; n <= 26; n++ {
		r := stopStoreRequest(f, n)
		r.Root = "/a"
		history.Entries = append(history.Entries, journal.StopEntry{
			Request: r,
			Phase:   journal.StopRefusedBeforeDispatch,
			Refusal: "cancelled_before_dispatch",
		})
	}
	withAdmission, _, err := history.Begin(next)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := document.EncodeStopLedger(testBinding, withAdmission)
	if err != nil {
		t.Fatal(err)
	}
	// Leave 100 bytes beyond admission: Stop intent fits, its original closure does not.
	remaining := document.StopLedgerMaxBytes - len(raw) - 100
	for i := range history.Entries {
		extra := remaining
		if extra > 4094 {
			extra = 4094
		}
		root := "/"
		left := extra + 1
		for left > 255 {
			part := 255
			if left == 256 {
				part = 254
			}
			root += strings.Repeat("a", part) + "/"
			left -= part + 1
		}
		root += strings.Repeat("a", left)
		history.Entries[i].Request.Root = root
		remaining -= extra
		if remaining == 0 {
			break
		}
	}
	if remaining != 0 {
		t.Fatal("fixture could not fill ledger")
	}
	withAdmission, _, err = history.Begin(next)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = document.EncodeStopLedger(testBinding, withAdmission)
	if err != nil || len(raw) != document.StopLedgerMaxBytes-100 {
		t.Fatal("admission fixture", len(raw), err)
	}
	withIntent := withAdmission.Clone()
	last := &withIntent.Entries[len(withIntent.Entries)-1]
	last.Phase = journal.StopEffectIntent
	if _, err := document.EncodeStopLedger(testBinding, withIntent); err != nil {
		t.Fatal("Stop intent should fit", err)
	}
	last.Phase = journal.StopAcknowledged
	last.Closure = &journal.StopClosure{
		EffectID:            next.StopEffectID,
		BackendGeneration:   next.BackendGeneration,
		RuntimeID:           next.RuntimeID,
		LifecycleID:         next.BootUUID,
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  next.BootUUID,
		ClosureDigest:       strings.Repeat("f", 64),
	}
	if !withIntent.Valid() {
		t.Fatal("invalid closure fixture")
	}
	if _, err := document.EncodeStopLedger(testBinding, withIntent); err == nil {
		t.Fatal("fixture must exhaust capacity at original Stop ACK")
	}
	historyRaw, err := document.EncodeStopLedger(testBinding, history)
	if err != nil {
		t.Fatal(err)
	}
	// Seed canonical retained history through the protected disk publication.
	if err := f.store.disk.BeginStopLedger(historyRaw); err != nil {
		t.Fatal(err)
	}
	// The oldest history makes room: the admitted Stop can be completed.
	store := restored(t, f)
	if _, admitted, err := store.BeginStop(context.Background(), next); err != nil || !admitted {
		t.Fatal(admitted, err)
	}
	state, err := store.StopStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	kept := len(state.Ledger.Entries)
	if kept < 1 || kept > len(history.Entries) || state.Ledger.Entries[kept-1].Request != next ||
		kept > 1 && state.Ledger.Entries[0].Request != history.Entries[len(history.Entries)+1-kept].Request {
		t.Fatal("not the oldest entries went", kept)
	}
	written, err := os.ReadFile(filepath.Join(f.root, stopLedgerName))
	if err != nil || !document.StopCompletionCapacity(written, state.Ledger.Entries[kept-1]) {
		t.Fatal("admitted unfinishable Stop", err)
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
	if err != nil || first || observed.Phase != journal.StopAdmissionIntent ||
		reopened.activeStopID != "" {
		t.Fatal("same UUID observation minted a dispatch right", err)
	}
	original := observed.Clone()
	original.Phase = journal.StopEffectIntent
	if err := reopened.AdvanceStop(ctx, r.OperationID, original); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("reopened owner advanced original Stop", err)
	}
	if err := refuseStop(ctx, reopened, r.OperationID); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("reopened owner fabricated no-dispatch proof", err)
	}
	if reopened.digest != originalDigest || reopened.current.Revision != originalRevision {
		t.Fatal("original approval changed instead of retaining custody")
	}
	state, err := reopened.StopStatus(ctx)
	if err != nil || !state.Restricted || len(state.Ledger.Entries) != 1 ||
		state.Ledger.Entries[0].Phase != journal.StopAdmissionIntent {
		t.Fatal("restored admission was lost after refused advancement", err)
	}
	if _, nextFirst, err := reopened.BeginStop(ctx, stopStoreRequest(f, 2)); !errors.Is(err, domain.ErrStopPending) || nextFirst {
		t.Fatal("new original admitted despite retained pending custody", err)
	}
}

func TestStopLateCancellationAfterPhasePublicationRevokesRightAndPreservesOriginal(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.faults.SyncDirectory = func(fd int) error {
		if err := unix.Fsync(fd); err != nil {
			return err
		}
		cancel() // the original phase can become visible, but not a new permit
		return nil
	}
	entry, _ := f.store.stops.Find(r.OperationID)
	entry.Phase = journal.StopEffectIntent
	if err := f.store.AdvanceStop(ctx, r.OperationID, entry); !errors.Is(err, domain.ErrStopUnknown) {
		t.Fatal("late cancellation after original publication did not return unknown", err)
	}
	if f.store.activeStopID != "" || !f.store.poisoned {
		t.Fatal("late cancellation retained a usable runtime right")
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(context.Background())
	if err != nil || !state.Restricted ||
		state.Ledger.Entries[0].Phase != journal.StopEffectIntent ||
		reopened.activeStopID != "" {
		t.Fatal("restart failed to retain the original effect intent", err)
	}
	if err := reopened.AdvanceStop(context.Background(), r.OperationID, entry); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("late-cancelled original was dispatched twice after reopen", err)
	}
	if _, first, err := reopened.BeginStop(context.Background(), r); err != nil || first {
		t.Fatal("observing cancelled original generated a new first permit", err)
	}
}

func TestStopOriginalIntentBeforeEffectFencesCurrentAuthorityWithoutC4WAL(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r := admittedStop(t, f, 1)
	ctx := context.Background()
	// The refusal names the Stop, so that who was refused need not ask again,
	// when the Stop may be over.
	if _, err := f.store.Status(ctx); !errors.Is(err, domain.ErrStopPending) || failure.Of(err) != failure.Refused ||
		err.Error() != fault.Unavailable().Error() {
		t.Fatal("pending Stop without C4 WAL disclosed approval, or did not name itself", err)
	}
	// A publication asked now is refused before any write, and says so.
	if err := f.store.UpdateApproval(ctx, repoport.ApprovalParams{
		Revision: f.store.current.Revision,
		Approval: f.approval.Clone(),
	}); failure.Of(err) != failure.Refused || fault.OutcomeUnknown(err) {
		t.Fatal("a refusal under a pending Stop reads as an unknown write", err)
	}
	c4, err := f.store.TransitionStatus(ctx)
	if err != nil || c4.Present || !c4.Restricted {
		t.Fatal("existing C4 status failed to reflect original prerequisite fence", err)
	}
	original, admitted, err := f.store.BeginStop(ctx, r)
	if err != nil || admitted || original.Phase != journal.StopAdmissionIntent {
		t.Fatal("duplicate granted another Stop", err)
	}
	second := stopStoreRequest(f, 2)
	if _, admitted, err = f.store.BeginStop(ctx, second); !errors.Is(err, domain.ErrStopPending) || admitted {
		t.Fatal("second parent crossed pending first Stop", err)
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
	entry.Phase = journal.StopEffectIntent
	if err := f.store.AdvanceStop(ctx, r.OperationID, entry); err != nil {
		t.Fatal(err)
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(ctx)
	if err != nil || !state.Restricted || state.Delivery != "not_recorded" ||
		state.Ledger.Entries[0].Phase != journal.StopEffectIntent {
		t.Fatal("restart lost original one-shot Stop intent", err)
	}
	if reopened.digest != beforeDigest || reopened.current.Revision != beforeRevision {
		t.Fatal("ordinary approval changed when Stop ACK was lost")
	}
	if _, first, err := reopened.BeginStop(ctx, stopStoreRequest(f, 2)); err == nil || first {
		t.Fatal("restart permitted a new parent Stop")
	}
	prior, first, err := reopened.BeginStop(ctx, r)
	if err != nil || first || prior.Phase != journal.StopEffectIntent {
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
	f.faults.SyncDirectory = func(int) error { return unix.EIO }
	if _, first, err := f.store.BeginStop(ctx, original); err == nil || first || !fault.OutcomeUnknown(err) || f.store.activeStopID != "" {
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
	if err != nil || !s.Present || !s.Restricted || s.Ledger.Entries[0].Phase != journal.StopAdmissionIntent {
		t.Fatal("first witness without ledger restored as fresh profile", err)
	}
}

func TestStopFirstLedgerUnknownRetainsOriginalAfterRestart(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	calls := 0
	f.faults.SyncDirectory = func(fd int) error {
		calls++
		if calls == 2 {
			return unix.EIO
		}
		return unix.Fsync(fd)
	}
	if _, first, err := f.store.BeginStop(ctx, stopStoreRequest(f, 1)); err == nil || first || !fault.OutcomeUnknown(err) || f.store.activeStopID != "" {
		t.Fatal("lost first ledger confirmation minted Stop dispatch", err)
	}
	if calls != 2 {
		t.Fatal("fixture did not reach the ledger publication boundary", calls)
	}
	reopened := restored(t, f)
	s, err := reopened.StopStatus(ctx)
	if err != nil || !s.Restricted || !s.Present || s.Ledger.Entries[0].Phase != journal.StopAdmissionIntent {
		t.Fatal("qualified restart lost original uncertain admission", err)
	}
	if _, admitted, err := reopened.BeginStop(ctx, stopStoreRequest(f, 2)); err == nil || admitted {
		t.Fatal("second UUID admitted after unknown first ledger publication", err)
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
	if !errors.Is(loser.err, domain.ErrStopPending) {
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

func TestStopOnlyFreshFirstBeginGrantsRuntimeRightAndTerminalReleasesIt(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	r := admittedStop(t, f, 1)
	if f.store.activeStopID != r.OperationID {
		t.Fatal("confirmed first admission lacked original runtime right")
	}
	prior, first, err := f.store.BeginStop(ctx, r)
	if err != nil || first || prior.Phase != journal.StopAdmissionIntent ||
		f.store.activeStopID != r.OperationID {
		t.Fatal("repeat did not remain observation-only", err)
	}
	foreign := stopStoreRequest(f, 2)
	nextForeign := journal.StopEntry{
		Request: foreign,
		Phase:   journal.StopEffectIntent,
	}
	if err := f.store.AdvanceStop(ctx, foreign.OperationID, nextForeign); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("foreign UUID advanced original lifetime", err)
	}
	if err := refuseStop(ctx, f.store, foreign.OperationID); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("foreign UUID supplied no-dispatch evidence", err)
	}
	if err := refuseStop(ctx, f.store, r.OperationID); err != nil {
		t.Fatal("fresh original could not make known no-dispatch refusal", err)
	}
	if f.store.activeStopID != "" {
		t.Fatal("known-terminal refusal left an effect right")
	}
	seen, first, err := f.store.BeginStop(ctx, r)
	if err != nil || first || seen.Phase != journal.StopRefusedBeforeDispatch ||
		f.store.activeStopID != "" {
		t.Fatal("observing terminal history regenerated original runtime right", err)
	}
	fresh, first, err := f.store.BeginStop(ctx, foreign)
	if err != nil || !first || fresh.Phase != journal.StopAdmissionIntent ||
		f.store.activeStopID != foreign.OperationID {
		t.Fatal("known terminal did not permit an independent fresh parent", err)
	}
	if err := refuseStop(ctx, f.store, r.OperationID); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("retired parent regained prior dispatch rights", err)
	}
	if err := refuseStop(ctx, f.store, foreign.OperationID); err != nil ||
		f.store.activeStopID != "" {
		t.Fatal("second original did not settle its runtime right", err)
	}
}

func TestStopUnknownRefusalPublicationCannotRegrantOriginalRight(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	f.faults.SyncDirectory = func(int) error { return unix.EIO }
	if err := refuseStop(context.Background(), f.store, r.OperationID); !fault.OutcomeUnknown(err) {
		t.Fatal("unconfirmed refusal publication was not unknown", err)
	}
	if f.store.activeStopID != "" || !f.store.poisoned {
		t.Fatal("unknown refusal retained the effect right")
	}
	if err := refuseStop(context.Background(), f.store, r.OperationID); err == nil {
		t.Fatal("original refused again after uncertain publication")
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(context.Background())
	if err != nil || state.Ledger.Entries[0].Phase != journal.StopRefusedBeforeDispatch ||
		reopened.activeStopID != "" {
		t.Fatal("restarted owner lost original known no-effect terminal bytes", err)
	}
	observed, first, err := reopened.BeginStop(context.Background(), r)
	if err != nil || first || observed.Phase != journal.StopRefusedBeforeDispatch ||
		reopened.activeStopID != "" {
		t.Fatal("a previously refused parent acquired a new runtime right", err)
	}
}
