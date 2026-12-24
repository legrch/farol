package access

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	stop "github.com/legrch/farol/modules/computer/domain/journal"
	"golang.org/x/sys/unix"
)

// The receipts in this test are controlled Go fixtures, not actual native or
// ProductSettings effects. It checks protected phase publication and retention.
func TestStopFullKnownPhaseHistoryRestoresAndAllowsOrdinaryNextParent(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	r := admittedStop(t, f, 1)
	entry, _ := f.store.stops.Find(r.OperationID)
	advance := func(phase stop.StopPhase) {
		t.Helper()
		entry.Phase = phase
		if err := f.store.AdvanceStop(ctx, r.OperationID, entry); err != nil {
			t.Fatal(phase, err)
		}
	}
	advance(stop.StopEffectIntent)
	entry.Closure = &stop.StopClosure{
		EffectID: r.StopEffectID, BackendGeneration: r.BackendGeneration,
		RuntimeID: r.RuntimeID, LifecycleID: "33333333-3333-4333-8333-333333333333",
		StopRevision: "1", PreparationRevision: "0",
		ClosureOperationID: "44444444-4444-4444-8444-444444444444",
		ClosureDigest:      strings.Repeat("f", 64),
	}
	advance(stop.StopAcknowledged)
	entry.SettingsIntent = &stop.StopSettingsPlan{
		EffectID: r.SettingsEffectID, ExpectedRevision: r.ExpectedRevision,
		ExpectedDigest: r.SettingsDigest, NextRevision: "2", NextDigest: strings.Repeat("1", 64),
		ComputerGeneration: r.ComputerGeneration, ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest: r.ConsentDigest,
	}
	advance(stop.StoppedSettingsIntent)
	entry.SettingsAck = &stop.StopSettingsReceipt{
		EffectID: r.SettingsEffectID, Revision: "2",
		DocumentDigest: strings.Repeat("1", 64), ComputerGeneration: r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration, ConsentDigest: r.ConsentDigest,
	}
	advance(stop.StoppedSettingsAcknowledged)
	advance(stop.StopCleanupIntent)
	entry.CleanupAck = &stop.StopCleanupReceipt{
		EffectID: r.CleanupEffectID, BackendGeneration: r.BackendGeneration,
		RuntimeID: r.RuntimeID, Digest: strings.Repeat("2", 64),
	}
	advance(stop.StopCleanupAcknowledged)
	advance(stop.StopComplete)
	if f.store.activeStopID != "" {
		t.Fatal("known complete chain retained native Stop advancement rights")
	}
	s, err := f.store.StopStatus(ctx)
	if err != nil || s.Restricted || s.Delivery != "not_recorded" {
		t.Fatal("complete historical record was not settled custody", err)
	}
	certificate, err := s.Ledger.Entries[0].Certificate()
	if err != nil || certificate.Request != r ||
		certificate.Closure != *entry.Closure ||
		certificate.Settings != *entry.SettingsAck ||
		certificate.Cleanup != *entry.CleanupAck {
		t.Fatal("original receipts were not retained", err)
	}
	// Even after every original ACK, old schema-1 C4 Begin cannot consume
	// a C7 parent without the accepted schema-2 single-WAL certificate link.
	if _, admitted, err := f.store.BeginTransition(ctx, transitionIntent); err == nil || admitted {
		t.Fatal("known terminal Stop became unlinked C4 child permission")
	}
	next := stopStoreRequest(f, 2)
	if _, first, err := f.store.BeginStop(ctx, next); err != nil || !first ||
		f.store.activeStopID != next.OperationID {
		t.Fatal("known-terminal record permanently blocked an ordinary next command", err)
	}
	reopened := restored(t, f)
	s, err = reopened.StopStatus(ctx)
	if err != nil || reopened.activeStopID != "" || !s.Restricted || len(s.Ledger.Entries) != 2 ||
		s.Ledger.Entries[0].Phase != stop.StopComplete || s.Ledger.Entries[1].Phase != stop.StopAdmissionIntent {
		t.Fatal("reopen lost terminal history or pending next operation", err)
	}
	if _, admitted, err := reopened.BeginTransition(ctx, transitionIntent); err == nil || admitted {
		t.Fatal("unlinked C4 child consumed an original certificate")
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
			factory := func(root string) (*disk, error) {
				d, err := openDisk(root)
				if err != nil {
					return nil, err
				}
				d.syncSnapshot = func(fd int) error {
					fileSyncs++
					if kind == "stop-file-sync" && fileSyncs == 2 {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				d.syncDirectory = func(fd int) error {
					directorySyncs++
					if kind == "stop-directory-sync" && directorySyncs == 2 {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				return d, nil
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

func TestStopLateContextCancellationAfterDurableAdmissionNeverGivesDispatch(t *testing.T) {
	f := fixtureState(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	syncs := 0
	f.store.disk.syncDirectory = func(fd int) error {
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
	if allowed || f.store.activeStopID != "" || !errors.Is(err, stop.ErrStopUnknown) || syncs < 2 {
		t.Fatal("late cancellation returned an original Stop effect permit", err)
	}
	if _, _, err := f.store.BeginStop(context.Background(), stopStoreRequest(f, 1)); err == nil {
		t.Fatal("poisoned original retried after cancellation")
	}
	reopened := restored(t, f)
	status, err := reopened.StopStatus(context.Background())
	if err != nil || !status.Restricted || status.Ledger.Entries[0].Phase != stop.StopAdmissionIntent {
		t.Fatal("late cancelled admission lost restrictive custody", err)
	}
}

func TestStopAdmissionReservesCompletionBeforePublishing(t *testing.T) {
	f := fixtureState(t)
	next := stopStoreRequest(f, 31)
	history := stop.StopLedger{Entries: []stop.StopEntry{}}
	for n := 1; n <= 26; n++ {
		r := stopStoreRequest(f, n)
		r.Root = "/a"
		history.Entries = append(history.Entries, stop.StopEntry{Request: r, Phase: stop.StopRefusedBeforeDispatch, Refusal: "cancelled_before_dispatch"})
	}
	withAdmission, _, err := history.Begin(next)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeStopLedger(testBinding, withAdmission)
	if err != nil {
		t.Fatal(err)
	}
	// Leave 100 bytes beyond admission: Stop intent fits, its original closure does not.
	remaining := stopLedgerMaxBytes - len(raw) - 100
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
	raw, err = encodeStopLedger(testBinding, withAdmission)
	if err != nil || len(raw) != stopLedgerMaxBytes-100 {
		t.Fatal("admission fixture", len(raw), err)
	}
	withIntent := withAdmission.Clone()
	last := &withIntent.Entries[len(withIntent.Entries)-1]
	last.Phase = stop.StopEffectIntent
	if _, err := encodeStopLedger(testBinding, withIntent); err != nil {
		t.Fatal("Stop intent should fit", err)
	}
	last.Phase = stop.StopAcknowledged
	last.Closure = &stop.StopClosure{EffectID: next.StopEffectID, BackendGeneration: next.BackendGeneration, RuntimeID: next.RuntimeID, LifecycleID: next.BootUUID, StopRevision: "1", PreparationRevision: "0", ClosureOperationID: next.BootUUID, ClosureDigest: strings.Repeat("f", 64)}
	if !withIntent.Valid() {
		t.Fatal("invalid closure fixture")
	}
	if _, err := encodeStopLedger(testBinding, withIntent); err == nil {
		t.Fatal("fixture must exhaust capacity at original Stop ACK")
	}
	historyRaw, err := encodeStopLedger(testBinding, history)
	if err != nil {
		t.Fatal(err)
	}
	// Seed canonical retained history through the protected disk publication.
	if err := f.store.disk.markStopWitness(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.disk.beginStopLedger(historyRaw); err != nil {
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
	if err != nil || !stopCompletionCapacity(written, state.Ledger.Entries[kept-1]) {
		t.Fatal("admitted unfinishable Stop", err)
	}
}

// The complete stored Stop ledger: a finished Stop with every receipt and an
// unresolved successor.
func TestStopLedgerDocumentGoldenBytes(t *testing.T) {
	const want = `{"schema":1,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"00000000-0000-4000-8000-000000000011","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","commandKind":"computer.update-access","commandDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","purpose":"workspace-change","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","expectedRevision":"1","computerGeneration":"3","connectorGeneration":"2","settingsDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","bootUuid":"22222222-2222-4222-8222-222222222222","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","stopEffectId":"00000000-0000-4000-8000-000000000012","settingsEffectId":"00000000-0000-4000-8000-000000000013","cleanupEffectId":"00000000-0000-4000-8000-000000000014"},"phase":"prerequisite_complete","closure":{"effectId":"00000000-0000-4000-8000-000000000012","backendGeneration":"backend","runtimeId":"runtime","lifecycleId":"22222222-2222-4222-8222-222222222222","stopRevision":"18446744073709551615","preparationRevision":"0","closureOperationId":"22222222-2222-4222-8222-222222222222","closureDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"},"settingsIntent":{"effectId":"00000000-0000-4000-8000-000000000013","expectedRevision":"1","expectedDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","nextRevision":"2","nextDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"settingsAck":{"effectId":"00000000-0000-4000-8000-000000000013","revision":"2","documentDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"cleanupAck":{"effectId":"00000000-0000-4000-8000-000000000014","backendGeneration":"backend","runtimeId":"runtime","digest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"}},{"request":{"operationId":"00000000-0000-4000-8000-000000000021","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","commandKind":"computer.update-access","commandDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","purpose":"workspace-change","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","expectedRevision":"1","computerGeneration":"3","connectorGeneration":"2","settingsDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","bootUuid":"22222222-2222-4222-8222-222222222222","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","stopEffectId":"00000000-0000-4000-8000-000000000022","settingsEffectId":"00000000-0000-4000-8000-000000000023","cleanupEffectId":"00000000-0000-4000-8000-000000000024"},"phase":"unresolved","closure":{"effectId":"00000000-0000-4000-8000-000000000022","backendGeneration":"backend","runtimeId":"runtime","lifecycleId":"22222222-2222-4222-8222-222222222222","stopRevision":"18446744073709551615","preparationRevision":"0","closureOperationId":"22222222-2222-4222-8222-222222222222","closureDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"},"settingsIntent":{"effectId":"00000000-0000-4000-8000-000000000023","expectedRevision":"1","expectedDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","nextRevision":"2","nextDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"settingsAck":{"effectId":"00000000-0000-4000-8000-000000000023","revision":"2","documentDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"unresolvedAt":"settings_ack","uncertainty":"cleanup_unconfirmed"}]}` + "\n"
	fixture := stateFixture{workspace: "/Users/a<b>&c\u2028ж"}
	entry := func(n int) stop.StopEntry {
		r := stopStoreRequest(fixture, n)
		digest := strings.Repeat("f", 64)
		return stop.StopEntry{Request: r, Phase: stop.StopComplete,
			Closure:        &stop.StopClosure{EffectID: r.StopEffectID, BackendGeneration: r.BackendGeneration, RuntimeID: r.RuntimeID, LifecycleID: r.BootUUID, StopRevision: "18446744073709551615", PreparationRevision: "0", ClosureOperationID: r.BootUUID, ClosureDigest: digest},
			SettingsIntent: &stop.StopSettingsPlan{EffectID: r.SettingsEffectID, ExpectedRevision: r.ExpectedRevision, ExpectedDigest: r.SettingsDigest, NextRevision: "2", NextDigest: digest, ComputerGeneration: r.ComputerGeneration, ConnectorGeneration: r.ConnectorGeneration, ConsentDigest: r.ConsentDigest},
			SettingsAck:    &stop.StopSettingsReceipt{EffectID: r.SettingsEffectID, Revision: "2", DocumentDigest: digest, ComputerGeneration: r.ComputerGeneration, ConnectorGeneration: r.ConnectorGeneration, ConsentDigest: r.ConsentDigest},
			CleanupAck:     &stop.StopCleanupReceipt{EffectID: r.CleanupEffectID, BackendGeneration: r.BackendGeneration, RuntimeID: r.RuntimeID, Digest: digest}}
	}
	unresolved := entry(2)
	unresolved.Phase, unresolved.UnresolvedAt, unresolved.Uncertainty, unresolved.CleanupAck = stop.StopUnresolved, stop.StoppedSettingsAcknowledged, "cleanup_unconfirmed", nil
	value := stop.StopLedger{Entries: []stop.StopEntry{entry(1), unresolved}}
	got, err := encodeStopLedger(testBinding, value)
	if err != nil || string(got) != want {
		t.Errorf("changed bytes: DocStop %q %v", got, err)
	}
	read, err := decodeStopLedger(testBinding, []byte(want))
	if err != nil || !reflect.DeepEqual(read, value) {
		t.Fatal("stored document no longer decodes", err)
	}
	if again, err := encodeStopLedger(testBinding, read); err != nil || string(again) != want {
		t.Fatal("changed bytes on rewrite", err)
	}
}
