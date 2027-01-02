package access

import (
	"encoding/json"
	"fmt"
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

func completeStopEntry(n int) journal.StopEntry {
	fixture := stateFixture{workspace: "/Users/a<b>&c\u2028ж"}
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

// The complete stored Stop ledger: a finished Stop with every receipt and an
// unresolved successor.
func TestStopLedgerDocumentGoldenBytes(t *testing.T) {
	const want = `{"schema":1,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"00000000-0000-4000-8000-000000000011","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","commandKind":"computer.update-access","commandDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","purpose":"workspace-change","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","expectedRevision":"1","computerGeneration":"3","connectorGeneration":"2","settingsDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","bootUuid":"22222222-2222-4222-8222-222222222222","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","stopEffectId":"00000000-0000-4000-8000-000000000012","settingsEffectId":"00000000-0000-4000-8000-000000000013","cleanupEffectId":"00000000-0000-4000-8000-000000000014"},"phase":"prerequisite_complete","closure":{"effectId":"00000000-0000-4000-8000-000000000012","backendGeneration":"backend","runtimeId":"runtime","lifecycleId":"22222222-2222-4222-8222-222222222222","stopRevision":"18446744073709551615","preparationRevision":"0","closureOperationId":"22222222-2222-4222-8222-222222222222","closureDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"},"settingsIntent":{"effectId":"00000000-0000-4000-8000-000000000013","expectedRevision":"1","expectedDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","nextRevision":"2","nextDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"settingsAck":{"effectId":"00000000-0000-4000-8000-000000000013","revision":"2","documentDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"cleanupAck":{"effectId":"00000000-0000-4000-8000-000000000014","backendGeneration":"backend","runtimeId":"runtime","digest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"}},{"request":{"operationId":"00000000-0000-4000-8000-000000000021","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","commandKind":"computer.update-access","commandDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","purpose":"workspace-change","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","expectedRevision":"1","computerGeneration":"3","connectorGeneration":"2","settingsDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","bootUuid":"22222222-2222-4222-8222-222222222222","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","stopEffectId":"00000000-0000-4000-8000-000000000022","settingsEffectId":"00000000-0000-4000-8000-000000000023","cleanupEffectId":"00000000-0000-4000-8000-000000000024"},"phase":"unresolved","closure":{"effectId":"00000000-0000-4000-8000-000000000022","backendGeneration":"backend","runtimeId":"runtime","lifecycleId":"22222222-2222-4222-8222-222222222222","stopRevision":"18446744073709551615","preparationRevision":"0","closureOperationId":"22222222-2222-4222-8222-222222222222","closureDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"},"settingsIntent":{"effectId":"00000000-0000-4000-8000-000000000023","expectedRevision":"1","expectedDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","nextRevision":"2","nextDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"settingsAck":{"effectId":"00000000-0000-4000-8000-000000000023","revision":"2","documentDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},"unresolvedAt":"settings_ack","uncertainty":"cleanup_unconfirmed"}]}` + "\n"
	unresolved := completeStopEntry(2)
	unresolved.Phase, unresolved.UnresolvedAt, unresolved.Uncertainty, unresolved.CleanupAck = journal.StopUnresolved, journal.StoppedSettingsAcknowledged, "cleanup_unconfirmed", nil
	value := journal.StopLedger{Entries: []journal.StopEntry{completeStopEntry(1), unresolved}}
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

func TestStopPhaseBytes(t *testing.T) {
	const prefix = `{"schema":1,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"00000000-0000-4000-8000-000000000011","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","commandKind":"computer.update-access","commandDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","purpose":"workspace-change","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","expectedRevision":"1","computerGeneration":"3","connectorGeneration":"2","settingsDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","bootUuid":"22222222-2222-4222-8222-222222222222","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","stopEffectId":"00000000-0000-4000-8000-000000000012","settingsEffectId":"00000000-0000-4000-8000-000000000013","cleanupEffectId":"00000000-0000-4000-8000-000000000014"},"phase":`
	const closure = `,"closure":{"effectId":"00000000-0000-4000-8000-000000000012","backendGeneration":"backend","runtimeId":"runtime","lifecycleId":"22222222-2222-4222-8222-222222222222","stopRevision":"18446744073709551615","preparationRevision":"0","closureOperationId":"22222222-2222-4222-8222-222222222222","closureDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"}`
	const plan = `,"settingsIntent":{"effectId":"00000000-0000-4000-8000-000000000013","expectedRevision":"1","expectedDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","nextRevision":"2","nextDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}`
	const saved = `,"settingsAck":{"effectId":"00000000-0000-4000-8000-000000000013","revision":"2","documentDigest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff","computerGeneration":"3","connectorGeneration":"2","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}`
	const cleanup = `,"cleanupAck":{"effectId":"00000000-0000-4000-8000-000000000014","backendGeneration":"backend","runtimeId":"runtime","digest":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"}`
	for _, tc := range []struct {
		phase  journal.StopPhase
		fields string
		sum    string
	}{
		{
			phase:  journal.StopAdmissionIntent,
			fields: `"admission_intent"`,
			sum:    "6e54bab26f9db8aa37ddbbc70959e2d6a0bc2fde5b73af574e006e2b633fc220",
		},
		{
			phase:  journal.StopEffectIntent,
			fields: `"stop_intent"`,
			sum:    "3e3f31fc36ebba3c14de54e82582823685851793f70d9a0949bc2b3487641163",
		},
		{
			phase:  journal.StopAcknowledged,
			fields: `"stop_ack"` + closure,
			sum:    "d3ee6cdd95ef641ad4a31180b920326a374c97f16fb15c73be1f541a6fe1685c",
		},
		{
			phase:  journal.StoppedSettingsIntent,
			fields: `"settings_intent"` + closure + plan,
			sum:    "a0835a910dd67af9b6e9a199e27273b223108563dc2e128107eb07a85ffc265b",
		},
		{
			phase:  journal.StoppedSettingsAcknowledged,
			fields: `"settings_ack"` + closure + plan + saved,
			sum:    "c9c538fbb950e9267d6953eea2ae527aaa63be64298f6eaffce8c87fe156fd5f",
		},
		{
			phase:  journal.StopCleanupIntent,
			fields: `"cleanup_intent"` + closure + plan + saved,
			sum:    "2e8a8c661286d6cc38dcbc8c6fd9ef391de8fbe4336226bbf82634eed4dc6fc5",
		},
		{
			phase:  journal.StopCleanupAcknowledged,
			fields: `"cleanup_ack"` + closure + plan + saved + cleanup,
			sum:    "74e3d2b0736d6a6b4c9826c1f2dbaa5644264f2383952b644379ed496e1ed9b2",
		},
		{
			phase:  journal.StopComplete,
			fields: `"prerequisite_complete"` + closure + plan + saved + cleanup,
			sum:    "ea1755212927bbb6564ca475b401a52abbed97e1829d4b8470e587f9c75af4fd",
		},
		{
			phase:  journal.StopRefusedBeforeDispatch,
			fields: `"refused_before_stop","refusal":"cancelled_before_dispatch"`,
			sum:    "0568b3de2a2d8935923f4b85697320fef970efb7d1dc837597af786ed4dab572",
		},
		{
			phase:  journal.StopUnresolved,
			fields: `"unresolved","unresolvedAt":"stop_intent","uncertainty":"stop_unconfirmed"`,
			sum:    "2fee6b909232b5b7c10be024dfb846dd47fd0bd67b1389c8360f14a4f81c44f6",
		},
	} {
		t.Run(string(tc.phase), func(t *testing.T) {
			full := completeStopEntry(1)
			e := journal.StopEntry{
				Request: full.Request,
				Phase:   tc.phase,
			}
			switch tc.phase {
			case journal.StopComplete, journal.StopCleanupAcknowledged:
				e.CleanupAck = full.CleanupAck
				fallthrough
			case journal.StopCleanupIntent, journal.StoppedSettingsAcknowledged:
				e.SettingsAck = full.SettingsAck
				fallthrough
			case journal.StoppedSettingsIntent:
				e.SettingsIntent = full.SettingsIntent
				fallthrough
			case journal.StopAcknowledged:
				e.Closure = full.Closure
			case journal.StopRefusedBeforeDispatch:
				e.Refusal = "cancelled_before_dispatch"
			case journal.StopUnresolved:
				e.UnresolvedAt = journal.StopEffectIntent
				e.Uncertainty = "stop_unconfirmed"
			}
			value := journal.StopLedger{Entries: []journal.StopEntry{e}}
			want := prefix + tc.fields + "}]}\n"
			raw, err := encodeStopLedger(testBinding, value)
			if err != nil || string(raw) != want || fmt.Sprintf("%x", digest(raw)) != tc.sum {
				t.Fatalf("changed ledger %q %x %v", raw, digest(raw), err)
			}
			if tc.phase == journal.StopAdmissionIntent {
				value.Released = e.Request.OperationID
				if released, err := encodeStopLedger(testBinding, value); err != nil || string(released) != want {
					t.Fatal("release changed the stored entry", err)
				}
				value.Released = ""
			}
			read, err := decodeStopLedger(testBinding, []byte(want))
			if err != nil || !reflect.DeepEqual(read, value) {
				t.Fatal("changed entry", err)
			}
		})
	}
}

func TestJournalAndStopLedgerRefusalBytes(t *testing.T) {
	const tail = `"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[]}` + "\n"
	const empty = `{"schema":1,` + tail
	if got, err := decodeJournal(testBinding, []byte(empty)); err != nil || got.Entries == nil || len(got.Entries) != 0 {
		t.Fatal("empty transition", got, err)
	}
	if got, err := decodeStopLedger(testBinding, []byte(empty)); err != nil || got.Entries == nil || len(got.Entries) != 0 {
		t.Fatal("empty stop", got, err)
	}
	for _, tc := range []struct {
		name string
		text string
	}{
		{"unknown", `{"schema":1,"unknown":0,` + tail},
		{"duplicate", `{"schema":1,"schema":1,` + tail},
		{"null", `{"schema":null,` + tail},
		{"wrong type", `{"schema":"1",` + tail},
		{"old", `{"schema":0,` + tail},
		{"null entries", `{"schema":1,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":null}` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkJournalRefusal(t, []byte(tc.text))
		})
	}
}

func checkJournalRefusal(t *testing.T, raw []byte) {
	t.Helper()
	const want = "COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)"
	if got, err := decodeJournal(testBinding, raw); err == nil || err.Error() != want || got.Entries != nil {
		t.Fatal("transition", got, err)
	}
	if got, err := decodeStopLedger(testBinding, raw); err == nil || err.Error() != want || got.Entries != nil || got.Released != "" {
		t.Fatal("stop", got, err)
	}
}

func TestStopChildBytes(t *testing.T) {
	const want = `{"schema":1,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"00000000-0000-4000-8000-000000000011","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","commandKind":"computer.confirm-workspace","commandDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","purpose":"workspace-change","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","expectedRevision":"1","computerGeneration":"3","connectorGeneration":"2","settingsDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","bootUuid":"22222222-2222-4222-8222-222222222222","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","stopEffectId":"00000000-0000-4000-8000-000000000012","settingsEffectId":"00000000-0000-4000-8000-000000000013","cleanupEffectId":"00000000-0000-4000-8000-000000000014","childOperationId":"11111111-1111-4111-8111-111111111111","childMode":"legacy-confirm","childIntentDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"phase":"admission_intent"}]}` + "\n"
	const sum = "c72e06929e7fb38f8056ec6334edb3affa33b8f824e757e9344580cd7433b2d7"
	r := completeStopEntry(1).Request
	r.CommandKind = "computer.confirm-workspace"
	r.ChildMode = "legacy-confirm"
	r.ChildOperationID = "11111111-1111-4111-8111-111111111111"
	r.ChildIntentDigest = r.RequestDigest
	value := journal.StopLedger{Entries: []journal.StopEntry{{
		Request: r,
		Phase:   journal.StopAdmissionIntent,
	}}}
	raw, err := encodeStopLedger(testBinding, value)
	if err != nil || string(raw) != want || fmt.Sprintf("%x", digest(raw)) != sum {
		t.Fatalf("changed child %q %x %v", raw, digest(raw), err)
	}
	if read, err := decodeStopLedger(testBinding, []byte(want)); err != nil || !reflect.DeepEqual(read, value) {
		t.Fatal("changed child request", err)
	}
}

// The stop prerequisite ledger.
func TestStopRecordsGoldenBytes(t *testing.T) {
	request := journal.StopRequest{
		OperationID:         "operation",
		RequestDigest:       "request",
		CommandKind:         "computer.rebind-workspace",
		CommandDigest:       "command",
		Purpose:             "workspace-change",
		ProfileID:           "profile",
		OwnerID:             "owner",
		ComputerID:          "computer",
		WorkspaceID:         "workspace",
		Root:                "/Users/a<b>&c\u2028ж",
		ConsentDigest:       "consent",
		ExpectedRevision:    "18446744073709551615",
		ComputerGeneration:  "2",
		ConnectorGeneration: "3",
		SettingsDigest:      "settings",
		BootUUID:            "boot",
		HostLifetimeID:      "host",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		BuildID:             "build",
		StopEffectID:        "stop",
		SettingsEffectID:    "set",
		CleanupEffectID:     "cleanup",
		ChildOperationID:    "child",
		ChildMode:           "enrolled-rebind",
		ChildIntentDigest:   "intent",
	}
	bare := request
	bare.WorkspaceID, bare.Root, bare.ChildOperationID, bare.ChildMode, bare.ChildIntentDigest = "", "", "", "", ""
	closure := journal.StopClosure{
		EffectID:            "stop",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		LifecycleID:         "lifecycle",
		StopRevision:        "5",
		PreparationRevision: "0",
		ClosureOperationID:  "closure",
		ClosureDigest:       "closed",
	}
	plan := journal.StopSettingsPlan{
		EffectID:            "set",
		ExpectedRevision:    "4",
		ExpectedDigest:      "settings",
		NextRevision:        "5",
		NextDigest:          "next",
		ComputerGeneration:  "2",
		ConnectorGeneration: "3",
		ConsentDigest:       "consent",
	}
	saved := journal.StopSettingsReceipt{
		EffectID:            "set",
		Revision:            "5",
		DocumentDigest:      "next",
		ComputerGeneration:  "2",
		ConnectorGeneration: "3",
		ConsentDigest:       "consent",
	}
	cleaned := journal.StopCleanupReceipt{
		EffectID:          "cleanup",
		BackendGeneration: "backend",
		RuntimeID:         "runtime",
		Digest:            "cleaned",
	}
	type body struct {
		Entries []stopEntryRow `json:"entries"`
	}
	for _, tc := range []struct {
		name  string
		value journal.StopLedger
		want  string
	}{
		{"StopNil", journal.StopLedger{}, `{"entries":null}`},
		{"StopEmpty", journal.StopLedger{Entries: []journal.StopEntry{}}, `{"entries":[]}`},
		{"StopFull", journal.StopLedger{Entries: []journal.StopEntry{
			{Request: bare, Phase: journal.StopRefusedBeforeDispatch, Refusal: "cancelled_before_dispatch"},
			{
				Request:        request,
				Phase:          journal.StopUnresolved,
				Closure:        &closure,
				SettingsIntent: &plan,
				SettingsAck:    &saved,
				CleanupAck:     &cleaned,
				UnresolvedAt:   journal.StopCleanupAcknowledged,
				Uncertainty:    "cleanup_unconfirmed",
			},
		}}, `{"entries":[{"request":{"operationId":"operation","requestDigest":"request","commandKind":"computer.rebind-workspace","commandDigest":"command","purpose":"workspace-change","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"","root":"","consentDigest":"consent","expectedRevision":"18446744073709551615","computerGeneration":"2","connectorGeneration":"3","settingsDigest":"settings","bootUuid":"boot","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"build","stopEffectId":"stop","settingsEffectId":"set","cleanupEffectId":"cleanup"},"phase":"refused_before_stop","refusal":"cancelled_before_dispatch"},{"request":{"operationId":"operation","requestDigest":"request","commandKind":"computer.rebind-workspace","commandDigest":"command","purpose":"workspace-change","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"workspace","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"consent","expectedRevision":"18446744073709551615","computerGeneration":"2","connectorGeneration":"3","settingsDigest":"settings","bootUuid":"boot","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"build","stopEffectId":"stop","settingsEffectId":"set","cleanupEffectId":"cleanup","childOperationId":"child","childMode":"enrolled-rebind","childIntentDigest":"intent"},"phase":"unresolved","closure":{"effectId":"stop","backendGeneration":"backend","runtimeId":"runtime","lifecycleId":"lifecycle","stopRevision":"5","preparationRevision":"0","closureOperationId":"closure","closureDigest":"closed"},"settingsIntent":{"effectId":"set","expectedRevision":"4","expectedDigest":"settings","nextRevision":"5","nextDigest":"next","computerGeneration":"2","connectorGeneration":"3","consentDigest":"consent"},"settingsAck":{"effectId":"set","revision":"5","documentDigest":"next","computerGeneration":"2","connectorGeneration":"3","consentDigest":"consent"},"cleanupAck":{"effectId":"cleanup","backendGeneration":"backend","runtimeId":"runtime","digest":"cleaned"},"unresolvedAt":"cleanup_ack","uncertainty":"cleanup_unconfirmed"}]}`},
	} {
		got, err := json.Marshal(body{Entries: stopEntryRows(tc.value.Entries)})
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read body
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(stopEntries(read.Entries), tc.value.Entries) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
