package access

import (
	"bytes"
	"context"
	"encoding/json"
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
)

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

// The complete stored WAL, schema 1 and the linked schema 2: binding, entries
// and the trailing newline.
func TestJournalDocumentGoldenBytes(t *testing.T) {
	const one, two = `{"schema":1,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"11111111-1111-4111-8111-111111111111","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"host"},"phase":"committed","native":{"effectId":"native","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawIntent":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawAck":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsIntent":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsAck":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishIntent":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishAck":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeIntent":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeAck":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"certificate":{"kind":"committed","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","settings":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publication":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"cleanup":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}}]}` + "\n", `{"schema":2,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"11111111-1111-4111-8111-111111111111","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"host"},"phase":"committed","native":{"effectId":"native","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawIntent":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawAck":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsIntent":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsAck":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishIntent":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishAck":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeIntent":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeAck":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"certificate":{"kind":"committed","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","settings":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publication":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"cleanup":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}},{"request":{"operationId":"22222222-2222-4222-8222-222222222222","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"host"},"parent":{"parentOperationId":"44444444-4444-4444-8444-444444444444","certificateDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mode":"legacy-confirm","childIntentDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","fullRequestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","settingsRevision":"18446744073709551615","settingsGeneration":"2","settingsDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"phase":"intent","native":{"effectId":"","digest":""},"withdrawIntent":{"effectId":"","digest":""},"withdrawAck":{"effectId":"","digest":""},"settingsIntent":{"effectId":"","digest":""},"settingsAck":{"effectId":"","digest":""},"publishIntent":{"effectId":"","digest":""},"publishAck":{"effectId":"","digest":""},"closeIntent":{"effectId":"","digest":""},"closeAck":{"effectId":"","digest":""}}]}` + "\n"
	digest := strings.Repeat("a", 64)
	receipt := func(effect string) journal.Receipt {
		return journal.Receipt{
			EffectID: effect,
			Digest:   digest,
		}
	}
	request := journal.Request{
		OperationID:        "11111111-1111-4111-8111-111111111111",
		RequestDigest:      digest,
		ConsentDigest:      strings.Repeat("b", 64),
		ProfileID:          testBinding.ProfileID,
		OwnerID:            testBinding.OwnerID,
		ComputerID:         testBinding.ComputerID,
		WorkspaceID:        "work",
		Root:               "/Users/a<b>&c\u2028ж",
		ExpectedRevision:   "18446744073709551615",
		ExpectedGeneration: "2",
		BootUUID:           "33333333-3333-4333-8333-333333333333",
		HostLifetimeID:     "host",
	}
	committed := journal.Entry{
		Request:        request,
		Phase:          journal.Committed,
		Native:         receipt("native"),
		Withdraw:       receipt("withdraw"),
		WithdrawAck:    receipt("withdraw"),
		Settings:       receipt("settings"),
		SettingsAck:    receipt("settings"),
		Publication:    receipt("publish"),
		PublicationAck: receipt("publish"),
		Cleanup:        receipt("close"),
		CleanupAck:     receipt("close"),
		Certificate: &journal.Certificate{
			Kind:          journal.Committed,
			RequestDigest: digest,
			ConsentDigest: request.ConsentDigest,
			Settings:      receipt("settings"),
			Publication:   receipt("publish"),
			Cleanup:       receipt("close"),
		},
	}
	child := request
	child.OperationID = "22222222-2222-4222-8222-222222222222"
	link := journal.AdmissionLink{
		ParentOperationID:  "44444444-4444-4444-8444-444444444444",
		CertificateDigest:  digest,
		Mode:               "legacy-confirm",
		ChildIntentDigest:  digest,
		FullRequestDigest:  digest,
		SettingsRevision:   child.ExpectedRevision,
		SettingsGeneration: child.ExpectedGeneration,
		SettingsDigest:     digest,
	}
	for name, tc := range map[string]struct {
		value journal.Journal
		want  string
	}{
		"DocOne": {journal.Journal{Entries: []journal.Entry{committed}}, one},
		"DocTwo": {journal.Journal{Entries: []journal.Entry{committed, {
			Request: child,
			Parent:  &link,
			Phase:   journal.Intent,
		}}}, two},
	} {
		got, err := encodeJournal(testBinding, tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %q %v", name, got, err)
		}
		read, err := decodeJournal(testBinding, []byte(tc.want))
		if err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Fatal(name, "stored document no longer decodes", err)
		}
		if again, err := encodeJournal(testBinding, read); err != nil || string(again) != tc.want {
			t.Fatal(name, "changed bytes on rewrite", err)
		}
	}
}

// storedJournal is one testdata file: the bytes an earlier version's writer
// stored for testBinding.
func storedJournal(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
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

var storedJournals = []struct {
	name       string
	restricted bool
	phases     []journal.Phase
}{
	{"intent", true, []journal.Phase{journal.Intent}},
	{"prepared", true, []journal.Phase{journal.Prepared}},
	{"withdraw-intent", true, []journal.Phase{journal.WithdrawIntent}},
	{"withdraw-ack", true, []journal.Phase{journal.WithdrawAcknowledged}},
	{"settings-intent", true, []journal.Phase{journal.SettingsIntent}},
	{"settings-ack", true, []journal.Phase{journal.SettingsAcknowledged}},
	{"publish-intent", true, []journal.Phase{journal.PublishIntent}},
	{"publish-ack", true, []journal.Phase{journal.PublishAcknowledged}},
	{"close-intent", true, []journal.Phase{journal.CloseIntent}},
	{"close-ack", true, []journal.Phase{journal.CloseAcknowledged}},
	{"committed", true, []journal.Phase{journal.Committed}},
	{"refused-intent", false, []journal.Phase{journal.Refused}},
	{"refused-prepared", false, []journal.Phase{journal.Refused}},
	{"recovery-pending", true, []journal.Phase{journal.Intent, journal.Intent}},
	{"discharged", true, []journal.Phase{journal.Intent, journal.Committed}},
	{"linked", true, []journal.Phase{journal.Intent}},
	{"linked-refused", false, []journal.Phase{journal.Refused}},
	{"linked-committed", true, []journal.Phase{journal.Committed, journal.Committed}},
}

// A start reads a stored journal, restricts as it says, leaves its bytes and
// completes the marker a crash did not leave.
func TestStoredJournalKeepsItsRestrictionThroughAStart(t *testing.T) {
	ctx := context.Background()
	for _, row := range storedJournals {
		for _, marked := range []bool{true, false} {
			t.Run(fmt.Sprint(row.name, " marked ", marked), func(t *testing.T) {
				f := fixtureState(t)
				approve(t, f)
				raw := storedJournal(t, row.name)
				layJournal(t, f, raw, marked)
				s, err := Open(f.root, testBinding, f.clock)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				state, err := s.TransitionStatus(ctx)
				if err != nil || !state.Present || state.Restricted != row.restricted || state.Delivery != "not_recorded" {
					t.Fatal(state, err)
				}
				phases := []journal.Phase{}
				for _, entry := range state.Journal.Entries {
					phases = append(phases, entry.Phase)
				}
				if want, err := decodeJournal(testBinding, raw); err != nil || !reflect.DeepEqual(state.Journal, want) || !slices.Equal(phases, row.phases) {
					t.Fatal("changed entries", phases, err)
				}
				if held, err := s.HasApproval(ctx); err != nil || !held {
					t.Fatal("approval history", held, err)
				}
				current, err := s.Status(ctx)
				if (err != nil) != row.restricted || !row.restricted && !current.ApprovalPresent {
					t.Fatal("restriction", current, err)
				}
				if row.restricted {
					revision := s.current.Revision
					if err := s.UpdateApproval(ctx, repoport.ApprovalParams{
						Revision: revision,
						Approval: f.approval.Clone(),
					}); err == nil || OutcomeUnknown(err) {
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
			s, err := openWithDisk(f.root, testBinding, f.clock, false, func(root string) (*disk, error) {
				d, err := openDisk(root)
				if err != nil {
					return nil, err
				}
				d.syncSnapshot = func(fd int) error {
					fileSyncs++
					if kind == "file" && fileSyncs == 2 {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				d.syncDirectory = func(fd int) error {
					directorySyncs++
					if kind == "directory" && directorySyncs == 2 {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				return d, nil
			})
			if err == nil {
				s.Close()
				t.Fatal("unsynced journal accepted")
			}
			if !OutcomeUnknown(err) {
				t.Fatal("classification", err)
			}
			if mark, err := os.ReadFile(filepath.Join(f.root, lockName)); err != nil || len(mark) != 0 {
				t.Fatal("marked before the journal was confirmed", mark, err)
			}
		})
	}
}

func TestTransitionPhaseBytes(t *testing.T) {
	sums := map[string]string{
		"close-ack":        "6160cd9e93f15c4525945e45491119f82b68069d66bc96ae4dcb1b529a7903df",
		"close-intent":     "cda011be98685f3abb486a46bd9fcd0f7e34be7f4f9b4472ffeba541d310ae6f",
		"committed":        "433e93103025615ce460146ac7e42f5479868c0464ece46940ccfe8065be992a",
		"discharged":       "da6dc19bd03a8774dd561f15a7c67b9ed7e2b7b9c4c4330b13e040fceacb8b15",
		"intent":           "620775ca701a8502a40560fe1a5057bf1dc7cedfe527fbe457c43d29e49c5b2b",
		"linked-committed": "36c27cd5f374f3d7707f906c846dec6fe1109fb8cc6424bc4690cb1ed8177a1e",
		"linked-refused":   "f5b052afadb1c34021310b10e19b721e9a22ee0ab9c6f80329b068350e39eb93",
		"linked":           "2fee1486cd170476381d03d2998241e54a3f25c33932b8ea0717ab8f78ad7582",
		"prepared":         "c3fa4c1b75fb60e21f8aec9b97c990454f43a9255e5ab04ec770627209948aed",
		"publish-ack":      "d1f175c920e4b5cb9c1159c380f184e8bdb4875ecefe95d6bec7341f478ffbbe",
		"publish-intent":   "c7c6a5ecce3d1de2ae05c9bdb35ecacd710722e312be2fca6c2a5232419d124c",
		"recovery-pending": "1b78339330a82af91d5dcee3de9d31b46bdb6dfaf791cd211b3e5c6615779300",
		"refused-intent":   "1e528ded0593841ab3bd6d7d0eba3adba47d9c411f889027f41622e3c87c8f76",
		"refused-prepared": "36ef13421455a215f888d8d7e8eebbeb9c6678d5da5c56a25ff6f325bfdcae52",
		"settings-ack":     "c6605a03ca1f63716017d71f3fc26cc203702fec16a3d728ea71763d245f445a",
		"settings-intent":  "84ffe5c2d6cf818ea04cb2a327f46819498f117136b4be679802fcc52c0f31f5",
		"withdraw-ack":     "b18c5c3e4e6fc6b314e33432ac9bd23e06b04d8c44c705d822267c9f3547674d",
		"withdraw-intent":  "4c9fb940883580fa37d73e5ab75ba67ed8b198f24a04a45c76186a66aa521653",
	}
	for _, row := range storedJournals {
		t.Run(row.name, func(t *testing.T) {
			want := storedJournal(t, row.name)
			value, err := decodeJournal(testBinding, want)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := encodeJournal(testBinding, value)
			if err != nil || !bytes.Equal(raw, want) || fmt.Sprintf("%x", digest(raw)) != sums[row.name] {
				t.Fatalf("changed journal %q %x %v", raw, digest(raw), err)
			}
		})
	}
}

// An empty receipt is a value struct. Its omitempty tag still writes both fields.
func TestJournalGoldenBytes(t *testing.T) {
	const a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const b = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const id1 = "11111111-1111-4111-8111-111111111111"
	const id2 = "22222222-2222-4222-8222-222222222222"
	const boot1 = "33333333-3333-4333-8333-333333333333"
	request := journal.Request{
		OperationID:        id1,
		RequestDigest:      a,
		ConsentDigest:      b,
		ProfileID:          "profile",
		OwnerID:            "owner",
		ComputerID:         "computer",
		WorkspaceID:        "workspace",
		Root:               "/Users/a<b>&c\u2028ж",
		ExpectedRevision:   "18446744073709551615",
		ExpectedGeneration: "2",
		BootUUID:           boot1,
		HostLifetimeID:     "runtime",
	}
	recovery := request
	recovery.OperationID, recovery.RecoveryParent = id2, id1
	other := func(n string) journal.Receipt {
		return journal.Receipt{
			EffectID: n,
			Digest:   a,
		}
	}
	link := journal.AdmissionLink{
		ParentOperationID:  "parent",
		CertificateDigest:  a,
		Mode:               "legacy-confirm",
		ChildIntentDigest:  b,
		FullRequestDigest:  a,
		SettingsRevision:   "4",
		SettingsGeneration: "2",
		SettingsDigest:     b,
	}
	full := journal.Entry{
		Request:        recovery,
		Parent:         &link,
		Phase:          journal.Committed,
		Native:         other("native"),
		Withdraw:       other("withdraw"),
		WithdrawAck:    other("withdraw-ack"),
		Settings:       other("settings"),
		SettingsAck:    other("settings-ack"),
		Publication:    other("publish"),
		PublicationAck: other("publish-ack"),
		Cleanup:        other("close"),
		CleanupAck:     other("close-ack"),
		Certificate: &journal.Certificate{
			Kind:          journal.Committed,
			RequestDigest: a,
			ConsentDigest: b,
			Settings:      other("settings-ack"),
			Publication:   other("publish-ack"),
			Cleanup:       other("close-ack"),
		},
		DischargedBy: id2,
	}
	type body struct {
		Entries []entryRow `json:"entries"`
	}
	for _, tc := range []struct {
		name  string
		value journal.Journal
		want  string
	}{
		{"JournalNil", journal.Journal{}, `{"entries":null}`},
		{"JournalEmpty", journal.Journal{Entries: []journal.Entry{}}, `{"entries":[]}`},
		{"JournalFull", journal.Journal{Entries: []journal.Entry{{
			Request: request,
			Phase:   journal.Intent,
		}, full}}, `{"entries":[{"request":{"operationId":"11111111-1111-4111-8111-111111111111","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"workspace","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"runtime"},"phase":"intent","native":{"effectId":"","digest":""},"withdrawIntent":{"effectId":"","digest":""},"withdrawAck":{"effectId":"","digest":""},"settingsIntent":{"effectId":"","digest":""},"settingsAck":{"effectId":"","digest":""},"publishIntent":{"effectId":"","digest":""},"publishAck":{"effectId":"","digest":""},"closeIntent":{"effectId":"","digest":""},"closeAck":{"effectId":"","digest":""}},{"request":{"operationId":"22222222-2222-4222-8222-222222222222","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"workspace","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"runtime","recoveryParent":"11111111-1111-4111-8111-111111111111"},"parent":{"parentOperationId":"parent","certificateDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mode":"legacy-confirm","childIntentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","fullRequestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","settingsRevision":"4","settingsGeneration":"2","settingsDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},"phase":"committed","native":{"effectId":"native","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawIntent":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawAck":{"effectId":"withdraw-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsIntent":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsAck":{"effectId":"settings-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishIntent":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishAck":{"effectId":"publish-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeIntent":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeAck":{"effectId":"close-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"certificate":{"kind":"committed","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","settings":{"effectId":"settings-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publication":{"effectId":"publish-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"cleanup":{"effectId":"close-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},"dischargedBy":"22222222-2222-4222-8222-222222222222"}]}`},
	} {
		got, err := json.Marshal(body{Entries: entryRows(tc.value.Entries)})
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read body
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(journalEntries(read.Entries), tc.value.Entries) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
