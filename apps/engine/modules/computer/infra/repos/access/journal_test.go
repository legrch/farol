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

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	transition "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"golang.org/x/sys/unix"
)

func TestContinuityWALRemovalCorruptionCannotResumeLegacyApproval(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	if _, _, e := f.store.BeginTransition(ctx, transitionIntent); e != nil {
		t.Fatal(e)
	}
	if e := f.store.Close(); e != nil {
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
	receipt := func(effect string) transition.Receipt { return transition.Receipt{EffectID: effect, Digest: digest} }
	request := transition.Request{OperationID: "11111111-1111-4111-8111-111111111111", RequestDigest: digest, ConsentDigest: strings.Repeat("b", 64),
		ProfileID: testBinding.ProfileID, OwnerID: testBinding.OwnerID, ComputerID: testBinding.ComputerID, WorkspaceID: "work", Root: "/Users/a<b>&c\u2028ж",
		ExpectedRevision: "18446744073709551615", ExpectedGeneration: "2", BootUUID: "33333333-3333-4333-8333-333333333333", HostLifetimeID: "host"}
	committed := transition.Entry{Request: request, Phase: transition.Committed, Native: receipt("native"), Withdraw: receipt("withdraw"), WithdrawAck: receipt("withdraw"),
		Settings: receipt("settings"), SettingsAck: receipt("settings"), Publication: receipt("publish"), PublicationAck: receipt("publish"), Cleanup: receipt("close"), CleanupAck: receipt("close"),
		Certificate: &transition.Certificate{Kind: transition.Committed, RequestDigest: digest, ConsentDigest: request.ConsentDigest, Settings: receipt("settings"), Publication: receipt("publish"), Cleanup: receipt("close")}}
	child := request
	child.OperationID = "22222222-2222-4222-8222-222222222222"
	link := transition.AdmissionLink{ParentOperationID: "44444444-4444-4444-8444-444444444444", CertificateDigest: digest, Mode: "legacy-confirm", ChildIntentDigest: digest,
		FullRequestDigest: digest, SettingsRevision: child.ExpectedRevision, SettingsGeneration: child.ExpectedGeneration, SettingsDigest: digest}
	for name, tc := range map[string]struct {
		value transition.Journal
		want  string
	}{
		"DocOne": {transition.Journal{Entries: []transition.Entry{committed}}, one},
		"DocTwo": {transition.Journal{Entries: []transition.Entry{committed, {Request: child, Parent: &link, Phase: transition.Intent}}}, two},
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

func openLaid(t *testing.T, f stateFixture, name string) *Store {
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
	phases     []transition.Phase
}{
	{"intent", true, []transition.Phase{transition.Intent}},
	{"prepared", true, []transition.Phase{transition.Prepared}},
	{"withdraw-intent", true, []transition.Phase{transition.WithdrawIntent}},
	{"withdraw-ack", true, []transition.Phase{transition.WithdrawAcknowledged}},
	{"settings-intent", true, []transition.Phase{transition.SettingsIntent}},
	{"settings-ack", true, []transition.Phase{transition.SettingsAcknowledged}},
	{"publish-intent", true, []transition.Phase{transition.PublishIntent}},
	{"publish-ack", true, []transition.Phase{transition.PublishAcknowledged}},
	{"close-intent", true, []transition.Phase{transition.CloseIntent}},
	{"close-ack", true, []transition.Phase{transition.CloseAcknowledged}},
	{"committed", true, []transition.Phase{transition.Committed}},
	{"refused-intent", false, []transition.Phase{transition.Refused}},
	{"refused-prepared", false, []transition.Phase{transition.Refused}},
	{"recovery-pending", true, []transition.Phase{transition.Intent, transition.Intent}},
	{"discharged", true, []transition.Phase{transition.Intent, transition.Committed}},
	{"linked", true, []transition.Phase{transition.Intent}},
	{"linked-refused", false, []transition.Phase{transition.Refused}},
	{"linked-committed", true, []transition.Phase{transition.Committed, transition.Committed}},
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
				phases := []transition.Phase{}
				for _, entry := range state.Journal.Entries {
					phases = append(phases, entry.Phase)
				}
				if want, err := decodeJournal(testBinding, raw); err != nil || !reflect.DeepEqual(state.Journal, want) || !slices.Equal(phases, row.phases) {
					t.Fatal("changed entries", phases, err)
				}
				if held, err := s.Approved(ctx); err != nil || !held {
					t.Fatal("approval history", held, err)
				}
				current, err := s.Status(ctx)
				if (err != nil) != row.restricted || !row.restricted && !current.ApprovalPresent {
					t.Fatal("restriction", current, err)
				}
				if row.restricted {
					revision := s.current.Revision
					if err := s.UpdateApproval(ctx, revision, f.approval.Clone()); err == nil || OutcomeUnknown(err) {
						t.Fatal("publication under a restriction", err)
					}
					if _, err := s.Admit(ctx, revision, f.admission, f.participant); err == nil {
						t.Fatal("admission under a restriction")
					}
					if err := s.RevokeApproval(ctx, revision); err == nil {
						t.Fatal("revocation under a restriction")
					}
					if err := s.WithOwnerApproval(ctx, func(Status, *authority.Approval) error { t.Fatal("exposed"); return nil }); err == nil {
						t.Fatal("protected read under a restriction")
					}
					if _, first, err := s.BeginStop(ctx, stopStoreRequest(f, 1)); !errors.Is(err, transition.ErrStopPending) || first {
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

func TestARefusedStoredJournalSynthesizesNoApproval(t *testing.T) {
	f := fixtureState(t)
	s := openLaid(t, f, "refused-intent")
	if v, err := s.Status(context.Background()); err != nil || v.ApprovalPresent {
		t.Fatal("refusal synthesized approval", v, err)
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

// The journal a Store opened is the one it answers over.
func TestStoredJournalChangedUnderAStoreClosesIt(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(string) error{
		"replaced": func(path string) error {
			raw, err := os.ReadFile(filepath.Join("testdata", "refused-prepared.json"))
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
