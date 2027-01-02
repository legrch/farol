package access

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"golang.org/x/sys/unix"
)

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

// The complete stored Stop ledger: a finished Stop with every receipt and an
// unresolved successor.
func TestStopLedgerDocumentGoldenBytes(t *testing.T) {
	const want = `{"schema":1,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"00000000-0000-4000-8000-000000000011","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","commandKind":"computer.update-access","commandDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","purpose":"workspace-change","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","expectedRevision":"1","computerGeneration":"3","connectorGeneration":"2","settingsDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","bootUuid":"22222222-2222-4222-8222-222222222222","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","stopEffectId":"00000000-0000-4000-8000-000000000012","settingsEffectId":"00000000-0000-4000-8000-000000000013","cleanupEffectId":"00000000-0000-4000-8000-000000000014"},"phase":"prerequisite_complete","closure":{"effectId":"00000000-0000-4000-8000-000000000012","backendGeneration":"backend","runtimeId":"runtime","lifecycleId":"22222222-2222-4222-8222-222222222222","stopRevision":"18446744073709551615","preparationRevision":"0","closureOperationId":"22222222-2222-4222-8222-222222222222","closureDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"},"settingsIntent":{"effectId":"00000000-0000-4000-8000-000000000013","expectedRevision":"1","expectedDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","nextRevision":"2","nextDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"settingsAck":{"effectId":"00000000-0000-4000-8000-000000000013","revision":"2","documentDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"cleanupAck":{"effectId":"00000000-0000-4000-8000-000000000014","backendGeneration":"backend","runtimeId":"runtime","digest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"}},{"request":{"operationId":"00000000-0000-4000-8000-000000000021","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","commandKind":"computer.update-access","commandDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","purpose":"workspace-change","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","expectedRevision":"1","computerGeneration":"3","connectorGeneration":"2","settingsDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","bootUuid":"22222222-2222-4222-8222-222222222222","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","stopEffectId":"00000000-0000-4000-8000-000000000022","settingsEffectId":"00000000-0000-4000-8000-000000000023","cleanupEffectId":"00000000-0000-4000-8000-000000000024"},"phase":"unresolved","closure":{"effectId":"00000000-0000-4000-8000-000000000022","backendGeneration":"backend","runtimeId":"runtime","lifecycleId":"22222222-2222-4222-8222-222222222222","stopRevision":"18446744073709551615","preparationRevision":"0","closureOperationId":"22222222-2222-4222-8222-222222222222","closureDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"},"settingsIntent":{"effectId":"00000000-0000-4000-8000-000000000023","expectedRevision":"1","expectedDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","nextRevision":"2","nextDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"settingsAck":{"effectId":"00000000-0000-4000-8000-000000000023","revision":"2","documentDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"unresolvedAt":"settings_ack","uncertainty":"cleanup_unconfirmed"}]}` + "\n"
	fixture := stateFixture{workspace: "/Users/a<b>&c\u2028ж"}
	entry := func(n int) journal.StopEntry {
		r := stopStoreRequest(fixture, n)
		digest := strings.Repeat("f", 64)
		return journal.StopEntry{
			Request: r,
			Phase:   journal.StopComplete,
			Closure: &journal.StopClosure{
				EffectID:            r.StopEffectID,
				BackendGeneration:   r.BackendGeneration,
				RuntimeID:           r.RuntimeID,
				LifecycleID:         r.BootUUID,
				StopRevision:        "18446744073709551615",
				PreparationRevision: "0",
				ClosureOperationID:  r.BootUUID,
				ClosureDigest:       digest,
			},
			SettingsIntent: &journal.StopSettingsPlan{
				EffectID:            r.SettingsEffectID,
				ExpectedRevision:    r.ExpectedRevision,
				ExpectedDigest:      r.SettingsDigest,
				NextRevision:        "2",
				NextDigest:          digest,
				ComputerGeneration:  r.ComputerGeneration,
				ConnectorGeneration: r.ConnectorGeneration,
				ConsentDigest:       r.ConsentDigest,
			},
			SettingsAck: &journal.StopSettingsReceipt{
				EffectID:            r.SettingsEffectID,
				Revision:            "2",
				DocumentDigest:      digest,
				ComputerGeneration:  r.ComputerGeneration,
				ConnectorGeneration: r.ConnectorGeneration,
				ConsentDigest:       r.ConsentDigest,
			},
			CleanupAck: &journal.StopCleanupReceipt{
				EffectID:          r.CleanupEffectID,
				BackendGeneration: r.BackendGeneration,
				RuntimeID:         r.RuntimeID,
				Digest:            digest,
			},
		}
	}
	unresolved := entry(2)
	unresolved.Phase, unresolved.UnresolvedAt, unresolved.Uncertainty, unresolved.CleanupAck = journal.StopUnresolved, journal.StoppedSettingsAcknowledged, "cleanup_unconfirmed", nil
	value := journal.StopLedger{Entries: []journal.StopEntry{entry(1), unresolved}}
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
