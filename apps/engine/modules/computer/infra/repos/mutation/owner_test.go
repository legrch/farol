package mutation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Synthetic canonical receipts only: no app publication, process or ACK proof.
func ownerInspectionFixture(t *testing.T, count int) (OwnerSelection, []ExpectedOwnerRecord, []settledBytes) {
	t.Helper()
	_, _, prepared := ownerFixture(t)
	selection := OwnerSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	var expected []ExpectedOwnerRecord
	var entries []settledBytes
	for n := 0; n < count; n++ {
		b := prepared.Binding()
		b.Identity.OperationID = fmt.Sprintf("owner-%03d", n)
		receipt := domain.Receipt{Operation: domain.WriteKind, RelativePath: b.RelativePath, Bytes: 12, AfterSHA256: strings.Repeat("b", 64)}
		if n%2 != 0 {
			before := strings.Repeat("c", 64)
			receipt.Operation, receipt.Replacements, receipt.BeforeSHA256 = domain.EditKind, 1, &before
		}
		state, err := domain.Restore(b, domain.Completed, &receipt, nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := encode(state)
		if err != nil {
			t.Fatal(err)
		}
		key, err := recordKey(b.Identity)
		if err != nil {
			t.Fatal(err)
		}
		expected = append(expected, ExpectedOwnerRecord{Key: key, SHA256: ownerInspectionHash(raw), Binding: b})
		entries = append(entries, settledBytes{key: key, raw: raw})
	}
	return selection, expected, entries
}

func ownerInspectionHash(raw []byte) string {
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func ownerTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	bounded, err := boundOwnerInspection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return bounded
}

func TestOwnerInspectionPureBoundsAndCopies(t *testing.T) {
	for _, count := range []int{1, 2, 5, 128} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			selection, expected, entries := ownerInspectionFixture(t, count)
			original := append([]ExpectedOwnerRecord(nil), expected...)
			closed, err := selectOwner(selection, expected)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(original, expected) {
				t.Fatal("selection reordered caller inputs")
			}
			expected[0] = ExpectedOwnerRecord{}
			o := &settledPureObservation{entries: entries}
			before := make([]settledBytes, len(entries))
			for n, entry := range entries {
				before[n] = settledBytes{key: entry.key, raw: bytes.Clone(entry.raw)}
			}
			var callback OwnerInspection
			out, err := observeOwnerCompleted(ownerTestContext(t), closed, o, func(meta OwnerInspection) error {
				callback = meta
				if len(meta.Retained) != count {
					t.Fatal("lost retained records")
				}
				for n, r := range meta.Retained {
					if r.Key != closed[n].Key || r.SHA256 != closed[n].SHA256 || r.Identity != closed[n].Binding.Identity {
						t.Fatal("lost immutable observation")
					}
				}
				meta.Retained[0] = OwnerRetainedRecord{}
				return nil
			})
			if err != nil || out == nil || o.inventories != 1 || o.rechecks != 2 || out.Retained[0].Key == "" {
				t.Fatal(out, err, o)
			}
			out.Retained[0].Key = "returned-mutation"
			if callback.Retained[0].Key != "" || closed[0].Key == "returned-mutation" {
				t.Fatal("callback/result/input alias")
			}
			if !reflect.DeepEqual(before, entries) {
				t.Fatal("qualification changed observation")
			}
		})
	}
}

func TestOwnerInspectionPureSelectionRefusals(t *testing.T) {
	cases := map[string]func(*OwnerSelection, *[]ExpectedOwnerRecord){
		"zero":           func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { *e = nil },
		"129":            func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { *e = make([]ExpectedOwnerRecord, 129) },
		"duplicate":      func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[1] = (*e)[0] },
		"key":            func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].Key = "../outside" },
		"hash":           func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].SHA256 = "bad" },
		"upper-hash":     func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].SHA256 = strings.Repeat("A", 64) },
		"owner":          func(s *OwnerSelection, _ *[]ExpectedOwnerRecord) { s.OwnerID = "other" },
		"profile":        func(s *OwnerSelection, _ *[]ExpectedOwnerRecord) { s.ProfileID = "other" },
		"computer":       func(s *OwnerSelection, _ *[]ExpectedOwnerRecord) { s.ComputerID = "other" },
		"empty-selector": func(s *OwnerSelection, _ *[]ExpectedOwnerRecord) { s.OwnerID = "" },
		"large-selector": func(s *OwnerSelection, _ *[]ExpectedOwnerRecord) { s.ProfileID = strings.Repeat("x", 161) },
		"task-scope":     func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].Binding.Identity.Scope = "" },
		"connector-scope": func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) {
			(*e)[0].Binding.Identity.Scope = domain.ScopeConnector
		},
		"task-identity":   func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].Binding.Identity.TaskID = "task" },
		"empty-operation": func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].Binding.Identity.OperationID = "" },
		"generation": func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) {
			(*e)[0].Binding.ComputerGeneration = domain.MaxSafeInteger + 1
		},
		"workspace":      func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].Binding.WorkspaceID = "" },
		"path":           func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].Binding.RelativePath = "../outside" },
		"request-digest": func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].Binding.RequestDigest = "bad" },
		"origin":         func(_ *OwnerSelection, e *[]ExpectedOwnerRecord) { (*e)[0].Binding.Connector.CallID = "call" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s, expected, _ := ownerInspectionFixture(t, 2)
			change(&s, &expected)
			if got, err := selectOwner(s, expected); err == nil || got != nil {
				t.Fatal("invalid selection accepted")
			}
		})
	}
}

func TestOwnerInspectionPureCanonicalAndInventoryRefusals(t *testing.T) {
	for _, name := range []string{"empty", "missing", "extra", "duplicate", "stage", "swapped", "altered", "bad-json", "oversize", "noncanonical", "duplicate-field", "v1", "v3", "v4", "prepared", "failed", "unknown", "write-shape", "edit-shape", "receipt-path", "binding-generation", "binding-path", "binding-workspace", "binding-digest", "cross-owner", "cross-profile", "cross-computer"} {
		t.Run(name, func(t *testing.T) {
			s, expected, entries := ownerInspectionFixture(t, 2)
			closed, err := selectOwner(s, expected)
			if err != nil {
				t.Fatal(err)
			}
			state, err := decode(entries[0].raw)
			if err != nil {
				t.Fatal(err)
			}
			b := state.Binding()
			switch name {
			case "empty":
				entries = nil
			case "missing":
				entries = entries[:1]
			case "extra":
				entries = append(entries, entries[0])
			case "duplicate":
				entries[1] = entries[0]
			case "stage":
				entries[0].key = ".retained.tmp"
			case "swapped":
				entries[0].raw, entries[1].raw = entries[1].raw, entries[0].raw
			case "altered":
				entries[0].raw = bytes.Replace(entries[0].raw, []byte(`"bytes":12`), []byte(`"bytes":13`), 1)
			case "bad-json":
				entries[0].raw = []byte("{")
			case "oversize":
				entries[0].raw = bytes.Repeat([]byte("x"), maxRecordBytes+1)
			case "noncanonical":
				entries[0].raw = append(entries[0].raw, ' ')
			case "duplicate-field":
				entries[0].raw = bytes.Replace(entries[0].raw, []byte(`"schemaVersion":2`), []byte(`"schemaVersion":2,"schemaVersion":2`), 1)
			case "v1", "v3", "v4":
				entries[0].raw = bytes.Replace(entries[0].raw, []byte(`"schemaVersion":2`), []byte(`"schemaVersion":`+name[1:]), 1)
			case "prepared", "failed", "unknown":
				state, err = domain.NewPrepared(b)
				if name != "prepared" {
					f := domain.Failure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "native-workspace"}
					if name == "unknown" {
						f.Code = "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
					}
					state, err = state.Refuse(f)
				}
				if err != nil {
					t.Fatal(err)
				}
				entries[0].raw, err = encode(state)
				if err != nil {
					t.Fatal(err)
				}
			case "write-shape":
				entries[0].raw = bytes.Replace(entries[0].raw, []byte(`"replacements":0`), []byte(`"replacements":1`), 1)
			case "edit-shape":
				entries[0].raw = bytes.Replace(entries[0].raw, []byte(`"operation":"write"`), []byte(`"operation":"edit"`), 1)
			case "receipt-path":
				entries[0].raw = bytes.Replace(entries[0].raw, []byte(`"relativePath":"file.md"`), []byte(`"relativePath":"other.md"`), 1)
			case "binding-generation":
				b.ComputerGeneration++
			case "binding-path":
				b.RelativePath = "other.md"
			case "binding-workspace":
				b.WorkspaceID = "other"
			case "binding-digest":
				b.RequestDigest = strings.Repeat("d", 64)
			case "cross-owner":
				b.Identity.OwnerID = "other"
			case "cross-profile":
				b.Identity.ProfileID = "other"
			case "cross-computer":
				b.Identity.ComputerID = "other"
			}
			if strings.HasPrefix(name, "binding-") || strings.HasPrefix(name, "cross-") {
				receipt := state.Receipt()
				receipt.RelativePath = b.RelativePath
				state, err = domain.Restore(b, domain.Completed, receipt, nil)
				if err != nil {
					t.Fatal(err)
				}
				entries[0].raw, err = encode(state)
				if err != nil {
					t.Fatal(err)
				}
			}
			// Rebind the independently selected byte digest except in the digest
			// mismatch case, so codec/phase/binding checks must themselves refuse.
			if name != "altered" && len(entries) > 0 {
				for n := range closed {
					for _, entry := range entries {
						if entry.key == closed[n].Key {
							closed[n].SHA256 = ownerInspectionHash(entry.raw)
						}
					}
				}
			}
			if out, err := qualifyOwner(entries, closed); err == nil || out != nil {
				t.Fatal("unsafe owner records accepted", name)
			}
		})
	}
	// Valid canonical neighboring policies remain disjoint in both directions.
	s, expected, _ := settledPureFixture(t)
	owner := make([]ExpectedOwnerRecord, len(expected))
	for n, e := range expected {
		owner[n] = ExpectedOwnerRecord{Key: e.Key, SHA256: e.SHA256, Binding: e.Binding}
	}
	if _, err := selectOwner(OwnerSelection{OwnerID: s.OwnerID, ProfileID: s.ProfileID, ComputerID: s.ComputerID}, owner); err == nil {
		t.Fatal("connector selection admitted")
	}
	_, owners, _ := ownerInspectionFixture(t, 2)
	for n, e := range owners {
		expected[n] = ExpectedSettledRecord{Key: e.Key, SHA256: e.SHA256, Binding: e.Binding}
	}
	if _, err := selectSettled(s, expected); err == nil {
		t.Fatal("old exact-two predicate broadened")
	}
}

// A valid neighboring canonical record still refuses with its exact byte digest,
// including when mixed into an otherwise valid owner set.
func TestOwnerInspectionPureCanonicalNeighborRefusal(t *testing.T) {
	_, _, task := fixture()
	taskRaw, err := encode(completed(t, task))
	if err != nil {
		t.Fatal(err)
	}
	_, _, connectors := settledPureFixture(t)
	_, _, scope, intent := processFixture()
	processRaw, err := encodeProcess(scope, intent)
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"task-v1": taskRaw, "connector-v3": connectors[0].raw, "process-v4": processRaw} {
		t.Run(name, func(t *testing.T) {
			selection, expected, entries := ownerInspectionFixture(t, 2)
			entries[0].raw = raw
			expected[0].SHA256 = ownerInspectionHash(raw)
			closed, err := selectOwner(selection, expected)
			if err != nil {
				t.Fatal(err)
			}
			if out, err := qualifyOwner(entries, closed); err == nil || out != nil {
				t.Fatal("canonical neighbor admitted")
			}
		})
	}
}

// Models a context whose absolute deadline has expired before its timer updates
// Err/Done. Deadline is deliberately mutable to detect accidental renewal.
type ownerLagContext struct {
	context.Context
	deadline time.Time
	calls    int
}

func (c *ownerLagContext) Deadline() (time.Time, bool) { c.calls++; return c.deadline, true }

func TestOwnerInspectionPureDeadlineCapture(t *testing.T) {
	for _, ctx := range []context.Context{nil, context.Background(), &ownerLagContext{Context: context.Background(), deadline: time.Now().Add(-time.Second)}} {
		if _, err := boundOwnerInspection(ctx); err == nil {
			t.Fatal("missing/expired original deadline accepted")
		}
	}
	lag := &ownerLagContext{Context: context.Background(), deadline: time.Now().Add(100 * time.Millisecond)}
	bounded, err := boundOwnerInspection(lag)
	if err != nil {
		t.Fatal(err)
	}
	original, _ := bounded.Deadline()
	lag.deadline = original.Add(time.Hour)
	time.Sleep(time.Until(original) + time.Millisecond)
	if bounded.Err() != context.DeadlineExceeded || lag.Err() != nil || lag.calls != 1 {
		t.Fatal("renewed bound or trusted lagging timer", lag.calls)
	}
}

func TestOwnerInspectionPureVisitorAndFinalChecks(t *testing.T) {
	for _, name := range []string{"success", "visitor-error", "cancel-visitor", "late-visitor", "late-visitor-nil", "postcheck-error", "postcheck-cancel", "postcheck-expiry", "inventory-cancel", "precheck-error"} {
		t.Run(name, func(t *testing.T) {
			s, expected, entries := ownerInspectionFixture(t, 2)
			closed, err := selectOwner(s, expected)
			if err != nil {
				t.Fatal(err)
			}
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			lag := &ownerLagContext{Context: parent, deadline: time.Now().Add(time.Hour)}
			if strings.HasPrefix(name, "late-visitor") || name == "postcheck-expiry" {
				lag.deadline = time.Now().Add(100 * time.Millisecond)
			}
			bounded, err := boundOwnerInspection(lag)
			if err != nil {
				t.Fatal(err)
			}
			o := &settledPureObservation{entries: entries}
			if name == "inventory-cancel" {
				o.onInventory = cancel
			}
			o.check = func(n int) error {
				if name == "precheck-error" && n == 1 || name == "postcheck-error" && n == 2 {
					return errors.New("unqualified final state")
				}
				if n == 2 && name == "postcheck-cancel" {
					cancel()
				}
				if n == 2 && name == "postcheck-expiry" {
					time.Sleep(time.Until(lag.deadline) + time.Millisecond)
				}
				return nil
			}
			sentinel := errors.New("trusted visitor error")
			visits := 0
			out, err := observeOwnerCompleted(bounded, closed, o, func(OwnerInspection) error {
				visits++
				if name == "cancel-visitor" {
					cancel()
				}
				if strings.HasPrefix(name, "late-visitor") {
					time.Sleep(time.Until(lag.deadline) + time.Millisecond)
				}
				if name == "success" || name == "late-visitor-nil" {
					return nil
				}
				return sentinel
			})
			if name == "success" {
				if err != nil || out == nil {
					t.Fatal(out, err)
				}
			} else {
				if err == nil || out != nil {
					t.Fatal("failed observation returned result", out, err)
				}
				if (name == "visitor-error") != errors.Is(err, sentinel) {
					t.Fatal("error precedence changed", err)
				}
			}
			if name == "inventory-cancel" || name == "precheck-error" {
				if visits != 0 {
					t.Fatal("visitor ran after initial refusal")
				}
			} else if visits != 1 || o.rechecks != 2 {
				t.Fatal("missing final check or repeated visitor", visits, o.rechecks)
			}
			if lag.calls != 1 {
				t.Fatal("deadline renewed", lag.calls)
			}
		})
	}
}

func TestOwnerInspectionPureInvalidPublicInputs(t *testing.T) {
	s, expected, _ := ownerInspectionFixture(t, 1)
	ctx, cancel := context.WithCancel(ownerTestContext(t))
	cancel()
	root := Root{Path: "/private/tmp/not-opened", Device: 1, Inode: 2}
	for _, current := range []context.Context{nil, context.Background(), ctx} {
		if out, err := InspectOwnerCompleted(current, root, s, expected, func(OwnerInspection) error { t.Fatal("visitor called"); return nil }); err == nil || out != nil {
			t.Fatal("invalid context accepted")
		}
	}
	if out, err := InspectOwnerCompleted(ownerTestContext(t), Root{}, s, expected, func(OwnerInspection) error { return nil }); err == nil || out != nil {
		t.Fatal("invalid root accepted")
	}
	if out, err := InspectOwnerCompleted(ownerTestContext(t), root, s, expected, nil); err == nil || out != nil {
		t.Fatal("nil visitor accepted")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		if out, err := InspectOwnerCompleted(ownerTestContext(t), root, s, expected, func(OwnerInspection) error { t.Fatal("unsupported native visitor"); return nil }); err == nil || out != nil {
			t.Fatal("unsupported platform accepted")
		}
	}
}

func ownerFixture(t *testing.T) (*Repository, *memory, *domain.State) {
	t.Helper()
	r, m, _ := fixture()
	b := domain.Binding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: "op", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, ComputerGeneration: 7, WorkspaceID: "work", RelativePath: "file.md", RequestDigest: strings.Repeat("a", 64)}
	s, err := domain.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	return r, m, s
}

func TestOwnerV2ExactBytesAndDomainSeparatedKey(t *testing.T) {
	_, _, s := ownerFixture(t)
	want := `{"schemaVersion":2,"kind":"workspace_owner_mutation","record":{"identity":{"scope":"owner-settings","operationId":"op","ownerId":"owner","profileId":"profile","computerId":"computer"},"computerGeneration":7,"workspaceId":"work","relativePath":"file.md","requestDigest":"` + strings.Repeat("a", 64) + `","phase":"prepared","outcome":null}}` + "\n"
	raw, err := encode(s)
	if err != nil || string(raw) != want {
		t.Fatalf("owner prepared bytes: %q %v", raw, err)
	}
	key, err := recordKey(s.Binding().Identity)
	digest := sha256.Sum256([]byte(`["owner-settings-v2","op","owner","profile","computer"]`))
	if err != nil || key != hex.EncodeToString(digest[:])+".json" {
		t.Fatal("owner key domain or identity changed")
	}
	_, _, task := fixture()
	taskKey, err := recordKey(task.Binding().Identity)
	if err != nil || key == taskKey {
		t.Fatal("owner key overlaps task key")
	}
	for _, change := range []func(*domain.Identity){
		func(i *domain.Identity) { i.OperationID = "other" },
		func(i *domain.Identity) { i.OwnerID = "other" },
		func(i *domain.Identity) { i.ProfileID = "other" },
		func(i *domain.Identity) { i.ComputerID = "other" },
	} {
		i := s.Binding().Identity
		change(&i)
		changed, err := recordKey(i)
		if err != nil || changed == key {
			t.Fatal("owner identity dimension absent from key")
		}
	}
	for _, generation := range []uint64{0, domain.MaxSafeInteger} {
		b := s.Binding()
		b.ComputerGeneration = generation
		next, err := domain.NewPrepared(b)
		if err != nil {
			t.Fatal(err)
		}
		changed, err := recordKey(next.Binding().Identity)
		if err != nil || changed != key {
			t.Fatal("generation acquired a fresh key")
		}
	}
}

func TestOwnerV2RoundTripAllPhasesAndGenerations(t *testing.T) {
	_, _, s := ownerFixture(t)
	for _, generation := range []uint64{0, 7, domain.MaxSafeInteger} {
		b := s.Binding()
		b.ComputerGeneration = generation
		prepared, err := domain.NewPrepared(b)
		if err != nil {
			t.Fatal(err)
		}
		failed, err := prepared.Refuse(domain.Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Source: "authority-store"})
		if err != nil {
			t.Fatal(err)
		}
		unknown, err := prepared.Refuse(domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"})
		if err != nil {
			t.Fatal(err)
		}
		write := completed(t, prepared)
		before := strings.Repeat("c", 64)
		edit, err := prepared.Complete(domain.Receipt{Operation: domain.EditKind, RelativePath: "file.md", Bytes: domain.MaxBytes, Replacements: domain.MaxEdits, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)})
		if err != nil {
			t.Fatal(err)
		}
		for _, state := range []*domain.State{prepared, write, edit, failed, unknown} {
			raw, err := encode(state)
			if err != nil {
				t.Fatal(err)
			}
			got, err := decode(raw)
			if err != nil || got.Binding() != b || got.Phase() != state.Phase() {
				t.Fatal("owner roundtrip lost binding/phase", err)
			}
			if _, err = state.Apply(*got); err != nil {
				t.Fatal("roundtrip changed receipt/failure", err)
			}
			again, err := encode(got)
			if err != nil || !bytes.Equal(raw, again) {
				t.Fatal("owner bytes not canonical", err)
			}
		}
	}
}

func TestOwnerV2BoundedClassifiedFailuresOnly(t *testing.T) {
	_, _, s := ownerFixture(t)
	// These are classified codes/sources, never an open diagnostic string. Domain
	// Restore remains the single owner of allowed combinations and unknown phases.
	codes := []string{"WORKSPACE_INVALID_REQUEST", "WORKSPACE_POLICY_TOO_LARGE", "WORKSPACE_MUTATION_CANCELLED", "WORKSPACE_HELPER_UNTRUSTED", "WORKSPACE_INTERPRETER_UNTRUSTED", "WORKSPACE_PATH_REFUSED", "WORKSPACE_ROOT_CHANGED", "WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_A_FILE", "WORKSPACE_FILE_TOO_LARGE", "WORKSPACE_MUTATION_CONFLICT", "WORKSPACE_NOT_TEXT", "WORKSPACE_EDIT_NO_MATCH", "WORKSPACE_EDIT_NOT_UNIQUE", "WORKSPACE_EDIT_OVERLAP", "WORKSPACE_HELPER_FAILED", "WORKSPACE_METADATA_NOT_KEPT", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "COMPUTER_PARTICIPANT_NOT_FOUND", "COMPUTER_APPROVAL_NOT_FOUND", "AUTHORITY_OWNER_MISMATCH", "AUTHORITY_TASK_MISMATCH", "AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_EXPIRED", "AUTHORITY_INFLATION_DENIED", "AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED", "AUTHORITY_NETWORK_DENIED", "AUTHORITY_COMMAND_DENIED", "AUTHORITY_MUTATION_OWNERSHIP_DENIED"}
	sources := []string{"native-workspace", "operation-store", "computer-approval", "task-admission", "task-grant", "owner-restriction", "role", "computer-policy", "native-host", "authority-store"}
	for _, code := range codes {
		for _, source := range sources {
			f := domain.Failure{Code: code, Source: source}
			next, err := s.Refuse(f)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := encode(next)
			if err != nil {
				t.Fatal("classified owner failure refused", err)
			}
			got, err := decode(raw)
			if err != nil || got.Phase() != domain.Failed || *got.Failure() != f {
				t.Fatal("classified failure converted", err)
			}
		}
	}
	for _, source := range []string{"native-workspace", "operation-store"} {
		next, err := s.Refuse(domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: source})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := encode(next)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decode(raw)
		if err != nil || got.Phase() != domain.OutcomeUnknown || *got.Failure() != *next.Failure() {
			t.Fatal("unknown failure converted", err)
		}
	}
	for _, f := range []domain.Failure{
		{Code: "private diagnostic", Source: "authority-store"},
		{Code: "AUTHORITY_EXPIRED", Source: "/private/raw/path"},
		{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "authority-store"},
	} {
		if _, err := s.Refuse(f); err == nil {
			t.Fatal("unclassified failure accepted")
		}
	}
}

func TestOwnerV2UnicodeAndUTF16Bounds(t *testing.T) {
	_, _, s := ownerFixture(t)
	b := s.Binding()
	b.Identity.OperationID = "<>&😀\u2028\u2029\x00\b\f\n\r\t\\u2028"
	b.Identity.OwnerID = strings.Repeat("😀", 80)
	b.Identity.ProfileID = strings.Repeat("x", 160)
	b.Identity.ComputerID = "😀\\u2029"
	b.WorkspaceID = "<>&😀\u2028\\u2029"
	next, err := domain.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encode(next)
	if err != nil || !bytes.Contains(raw, []byte(quoteJS(b.Identity.OperationID))) || bytes.Contains(raw, []byte(`\u003c`)) {
		t.Fatalf("owner Unicode encoding: %q %v", raw, err)
	}
	got, err := decode(raw)
	if err != nil || got.Binding() != b {
		t.Fatal("owner Unicode roundtrip", err)
	}
	key, err := recordKey(b.Identity)
	i := b.Identity
	expected := `["owner-settings-v2",` + quoteJS(i.OperationID) + "," + quoteJS(i.OwnerID) + "," + quoteJS(i.ProfileID) + "," + quoteJS(i.ComputerID) + "]"
	digest := sha256.Sum256([]byte(expected))
	if err != nil || key != hex.EncodeToString(digest[:])+".json" {
		t.Fatal("owner Unicode key changed")
	}
}

func TestOwnerV2RejectsNoncanonicalMixedMissingAndOversizedRecords(t *testing.T) {
	_, _, s := ownerFixture(t)
	raw, err := encode(s)
	if err != nil {
		t.Fatal(err)
	}
	canonical := string(raw)
	cases := map[string]string{
		"no-newline":                   strings.TrimSuffix(canonical, "\n"),
		"extra-space":                  canonical + " ",
		"trailing-object":              canonical + "{}",
		"zero-version":                 strings.Replace(canonical, `"schemaVersion":2`, `"schemaVersion":0`, 1),
		"v1":                           strings.Replace(canonical, `"schemaVersion":2`, `"schemaVersion":1`, 1),
		"v3":                           strings.Replace(canonical, `"schemaVersion":2`, `"schemaVersion":3`, 1),
		"task-kind":                    strings.Replace(canonical, `workspace_owner_mutation`, `workspace_mutation`, 1),
		"case-kind":                    strings.Replace(canonical, `workspace_owner_mutation`, `WORKSPACE_OWNER_MUTATION`, 1),
		"duplicate-version":            strings.Replace(canonical, `"schemaVersion":2`, `"schemaVersion":2,"schemaVersion":2`, 1),
		"duplicate-id":                 strings.Replace(canonical, `"ownerId":"owner"`, `"ownerId":"owner","ownerId":"owner"`, 1),
		"unknown-envelope":             strings.Replace(canonical, `"record":`, `"extra":true,"record":`, 1),
		"unknown-record":               strings.Replace(canonical, `"phase":`, `"extra":true,"phase":`, 1),
		"unknown-identity":             strings.Replace(canonical, `"ownerId":"owner"`, `"ownerId":"owner","extra":true`, 1),
		"missing-scope":                strings.Replace(canonical, `"scope":"owner-settings",`, "", 1),
		"task-scope":                   strings.Replace(canonical, `"scope":"owner-settings"`, `"scope":"task"`, 1),
		"empty-scope":                  strings.Replace(canonical, `"scope":"owner-settings"`, `"scope":""`, 1),
		"missing-generation":           strings.Replace(canonical, `"computerGeneration":7,`, "", 1),
		"null-generation":              strings.Replace(canonical, `"computerGeneration":7`, `"computerGeneration":null`, 1),
		"unknown-phase":                strings.Replace(canonical, `"phase":"prepared"`, `"phase":"retry"`, 1),
		"empty-outcome":                strings.Replace(canonical, `"outcome":null`, `"outcome":{}`, 1),
		"missing-outcome":              strings.Replace(canonical, `,"outcome":null`, "", 1),
		"surrogate-high":               strings.Replace(canonical, `"ownerId":"owner"`, `"ownerId":"\ud800"`, 1),
		"surrogate-low":                strings.Replace(canonical, `"ownerId":"owner"`, `"ownerId":"\udc00"`, 1),
		"escaped-valid-surrogate-pair": strings.Replace(canonical, `"ownerId":"owner"`, `"ownerId":"\ud83d\ude00"`, 1),
		"alternate-string-escape":      strings.Replace(canonical, `"ownerId":"owner"`, `"ownerId":"\u006fwner"`, 1),
		"case-field":                   strings.Replace(canonical, `"computerId":`, `"ComputerId":`, 1),
		"field-order":                  strings.Replace(canonical, `"operationId":"op","ownerId":"owner"`, `"ownerId":"owner","operationId":"op"`, 1),
	}
	for _, number := range []string{"7.0", "7e0", "07", "-0", "-1", "9007199254740992", "18446744073709551616", `"7"`} {
		cases["generation-"+number] = strings.Replace(canonical, `"computerGeneration":7`, `"computerGeneration":`+number, 1)
	}
	for _, field := range []string{"operationId", "ownerId", "profileId", "computerId", "workspaceId", "requestDigest"} {
		// Replace individual fields directly so every other byte stays canonical.
		var value string
		switch field {
		case "operationId":
			value = "op"
		case "ownerId":
			value = "owner"
		case "profileId":
			value = "profile"
		case "computerId":
			value = "computer"
		case "workspaceId":
			value = "work"
		case "requestDigest":
			value = strings.Repeat("a", 64)
		}
		part := `"` + field + `":"` + value + `"`
		missing := strings.Replace(canonical, part+",", "", 1)
		if missing == canonical {
			missing = strings.Replace(canonical, ","+part, "", 1)
		}
		cases["missing-"+field] = missing
		cases["null-"+field] = strings.Replace(canonical, part, `"`+field+`":null`, 1)
		cases["empty-"+field] = strings.Replace(canonical, part, `"`+field+`":""`, 1)
		cases["overlimit-"+field] = strings.Replace(canonical, part, `"`+field+`":"`+strings.Repeat("x", 161)+`"`, 1)
		if field != "requestDigest" {
			cases["utf16-overlimit-"+field] = strings.Replace(canonical, part, `"`+field+`":"`+strings.Repeat("😀", 81)+`"`, 1)
		}
	}
	for _, part := range []string{`"sessionId":"session"`, `"sessionId":""`, `"taskId":"task"`, `"taskId":""`, `"taskEpoch":1`, `"taskEpoch":0`, `"participantId":"main"`, `"participantId":""`, `"computerGeneration":7`} {
		cases["task-field-"+part] = strings.Replace(canonical, `"scope":"owner-settings"`, `"scope":"owner-settings",`+part, 1)
	}
	// Missing generation is forbidden even when its valid domain value is zero.
	cases["missing-zero-generation"] = strings.Replace(strings.Replace(canonical, `"computerGeneration":7`, `"computerGeneration":0`, 1), `"computerGeneration":0,`, "", 1)
	cases["oversized"] = strings.Repeat("x", maxRecordBytes+1)
	cases["invalid-utf8"] = string([]byte{0xff})
	cases["empty"] = ""
	for name, candidate := range cases {
		t.Run(name, func(t *testing.T) {
			if candidate == canonical {
				t.Fatal("corruption fixture did not change the valid record")
			}
			got, err := decode([]byte(candidate))
			if got != nil {
				t.Fatal("corrupt owner record returned")
			}
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
}

func TestOwnerV2RejectsImpossibleOutcomesAndRawDiagnostics(t *testing.T) {
	_, _, s := ownerFixture(t)
	failed, err := s.Refuse(domain.Failure{Code: "AUTHORITY_EXPIRED", Source: "authority-store"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encode(failed)
	if err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []struct{ from, to string }{
		{`"code":"AUTHORITY_EXPIRED"`, `"code":"raw diagnostic"`},
		{`"source":"authority-store"`, `"source":"raw path"`},
		{`"source":"authority-store"`, `"source":"authority-store","diagnostic":"private"`},
		{`"code":"AUTHORITY_EXPIRED"`, `"code":"WORKSPACE_MUTATION_OUTCOME_UNKNOWN"`},
		{`"phase":"failed"`, `"phase":"prepared"`},
		{`"phase":"failed"`, `"phase":"completed"`},
		{`"phase":"failed"`, `"phase":"outcome_unknown"`},
		{`"source":"authority-store"`, `"source":"authority-store","receipt":null`},
	} {
		candidate := bytes.Replace(raw, []byte(replacement.from), []byte(replacement.to), 1)
		got, err := decode(candidate)
		if got != nil {
			t.Fatal("impossible outcome returned")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	final := completed(t, s)
	raw, err = encode(final)
	if err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []struct{ from, to string }{
		{`"kind":"workspace.mutation"`, `"kind":"raw"`},
		{`"bytes":12`, `"bytes":8388609`},
		{`"replacements":0`, `"replacements":257`},
		{`"beforeSha256":null`, `"beforeSha256":"bad"`},
		{`"relativePath":"file.md"`, `"relativePath":"` + strings.Repeat("x", 4097) + `"`},
		{`"receipt":{`, `"code":"AUTHORITY_EXPIRED","source":"authority-store","receipt":{`},
	} {
		got, err := decode(bytes.Replace(raw, []byte(replacement.from), []byte(replacement.to), 1))
		if got != nil {
			t.Fatal("invalid owner receipt returned")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	}
}

func TestV1RejectsEveryOwnerV2FieldAndEnvelope(t *testing.T) {
	_, _, s := fixture()
	raw, err := encode(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"scope":""`, `"scope":"task"`, `"scope":"owner-settings"`, `"profileId":""`, `"computerId":""`} {
		candidate := bytes.Replace(raw, []byte(`"operationId":"op"`), []byte(part+`,"operationId":"op"`), 1)
		got, err := decode(candidate)
		if got != nil {
			t.Fatal("v1 accepted owner identity field")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	for _, replacement := range []struct{ from, to string }{
		{`"workspaceId":`, `"computerGeneration":0,"workspaceId":`},
		{`"schemaVersion":1,"kind":"workspace_mutation"`, `"schemaVersion":2,"kind":"workspace_owner_mutation"`},
	} {
		got, err := decode(bytes.Replace(raw, []byte(replacement.from), []byte(replacement.to), 1))
		if got != nil {
			t.Fatal("v1 converted to owner format")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	}
}

func TestOwnerTargetRequiredInEveryJournalPhase(t *testing.T) {
	_, _, prepared := ownerFixture(t)
	failed, _ := prepared.Refuse(domain.Failure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "native-workspace"})
	unknown, _ := prepared.Refuse(domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "native-workspace"})
	for _, record := range []*domain.State{prepared, failed, unknown, completed(t, prepared)} {
		raw, err := encode(record)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{
			strings.Replace(string(raw), `"relativePath":"file.md",`, "", 1),
			strings.Replace(string(raw), `"relativePath":"file.md"`, `"relativePath":"../escape"`, 1),
			strings.Replace(string(raw), `"relativePath":"file.md"`, `"relativePath":null`, 1),
		} {
			if got, err := decode([]byte(bad)); got != nil || err == nil {
				t.Fatal("unbound target decoded")
			}
		}
	}
	// A different target still collides with the original operation key.
	b := prepared.Binding()
	b.RelativePath = "other.md"
	next, err := domain.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := recordKey(prepared.Binding().Identity)
	other, _ := recordKey(next.Binding().Identity)
	if key != other {
		t.Fatal("changed target acquired a new key")
	}
}

func TestOwnerRepositoryChangedBindingIsExistingConflictWithoutPublication(t *testing.T) {
	for _, phase := range []domain.Phase{domain.Prepared, domain.Completed, domain.Failed, domain.OutcomeUnknown} {
		t.Run(string(phase), func(t *testing.T) {
			r, m, s := ownerFixture(t)
			ctx := context.Background()
			admitted(t, r, s)
			stored := s
			var err error
			switch phase {
			case domain.Completed:
				stored = completed(t, s)
			case domain.Failed:
				stored, err = s.Refuse(domain.Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Source: "authority-store"})
			case domain.OutcomeUnknown:
				stored, err = s.Refuse(domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = r.Save(ctx, stored); err != nil {
				t.Fatal(err)
			}
			key, err := recordKey(s.Binding().Identity)
			if err != nil {
				t.Fatal(err)
			}
			before := bytes.Clone(m.files[key])
			creates, replaces := m.creates, m.replaces
			for name, change := range map[string]func(*domain.Binding){
				"generation":      func(b *domain.Binding) { b.ComputerGeneration++ },
				"zero-generation": func(b *domain.Binding) { b.ComputerGeneration = 0 },
				"workspace":       func(b *domain.Binding) { b.WorkspaceID = "other" },
				"digest":          func(b *domain.Binding) { b.RequestDigest = strings.Repeat("c", 64) },
			} {
				t.Run(name, func(t *testing.T) {
					b := s.Binding()
					change(&b)
					next, err := domain.NewPrepared(b)
					if err != nil {
						t.Fatal(err)
					}
					a, err := r.Admit(ctx, next)
					if err != nil || a.Status != repo.MutationExisting || a.Record == nil || a.Record.Binding() != s.Binding() || a.Record.Phase() != phase {
						t.Fatalf("changed binding minted permit/lost existing fact: %#v %v", a, err)
					}
					out, err := a.Record.Recover(b)
					var classified *authority.Failure
					if out != nil || !errors.As(err, &classified) || classified.Code != "COMPUTER_MUTATION_OPERATION_CONFLICT" || classified.Source != "operation-store" {
						t.Fatalf("changed binding did not conflict: %v %v", out, err)
					}
					code(t, r.Save(ctx, completed(t, next)), "WORKSPACE_MUTATION_BINDING_MISMATCH")
					if m.creates != creates || m.replaces != replaces || !bytes.Equal(m.files[key], before) || r.fenced {
						t.Fatal("binding conflict changed publication/storage state")
					}
				})
			}
			// A new injected observer sees the same original binding. This is not
			// native reopen/restart qualification and never permits effects.
			observer := newRepository(m)
			a, err := observer.Admit(ctx, s)
			if err != nil || a.Status != repo.MutationExisting || a.Record.Binding() != stored.Binding() || a.Record.Phase() != phase {
				t.Fatal("owner observer acquired execution", err)
			}
			loaded, err := observer.Load(ctx, s.Binding().Identity)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = stored.Apply(*loaded); err != nil || m.creates != creates || m.replaces != replaces {
				t.Fatal("observation changed terminal fact or storage", err)
			}
		})
	}
}

func TestOwnerRepositoryConcurrentGenerationsHaveOneFreshPermit(t *testing.T) {
	r, m, s := ownerFixture(t)
	type result struct {
		binding   domain.Binding
		admission repo.MutationAdmission
		err       error
	}
	results := make(chan result, 24)
	var wg sync.WaitGroup
	for n := range 24 {
		b := s.Binding()
		b.ComputerGeneration = uint64(n)
		next, err := domain.NewPrepared(b)
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			a, err := r.Admit(context.Background(), next)
			results <- result{binding: b, admission: a, err: err}
		})
	}
	wg.Wait()
	close(results)
	loaded, err := r.Load(context.Background(), s.Binding().Identity)
	if err != nil || loaded == nil {
		t.Fatal("owner record missing", err)
	}
	fresh := 0
	for v := range results {
		if v.err != nil || v.admission.Record == nil || v.admission.Record.Binding() != loaded.Binding() {
			t.Fatal("generation race did not coalesce", v.err)
		}
		switch v.admission.Status {
		case repo.MutationAdmitted:
			fresh++
			if v.binding != loaded.Binding() {
				t.Fatal("admitted a different binding")
			}
		case repo.MutationExisting:
		default:
			t.Fatal(v.admission.Status)
		}
	}
	if fresh != 1 || m.creates != 1 || m.replaces != 0 || len(m.files) != 1 {
		t.Fatalf("fresh=%d creates=%d replaces=%d files=%d", fresh, m.creates, m.replaces, len(m.files))
	}
}

func TestOwnerRepositoryTaskAndOwnerKeysStaySeparateAndCrossingFails(t *testing.T) {
	r, m, owner := ownerFixture(t)
	_, _, task := fixture()
	ctx := context.Background()
	admitted(t, r, task)
	admitted(t, r, owner)
	ownerKey, err := recordKey(owner.Binding().Identity)
	if err != nil {
		t.Fatal(err)
	}
	taskKey, err := recordKey(task.Binding().Identity)
	if err != nil || ownerKey == taskKey || m.creates != 2 || len(m.files) != 2 {
		t.Fatal("owner and task records shared a key")
	}
	ownerBytes, taskBytes := bytes.Clone(m.files[ownerKey]), bytes.Clone(m.files[taskKey])
	for _, s := range []*domain.State{owner, task} {
		a, err := r.Admit(ctx, s)
		if err != nil || a.Status != repo.MutationExisting || a.Record.Binding() != s.Binding() {
			t.Fatal("scopes interfered", err)
		}
	}
	m.files[ownerKey], m.files[taskKey] = taskBytes, ownerBytes
	for _, s := range []*domain.State{owner, task} {
		got, err := r.Load(ctx, s.Binding().Identity)
		if got != nil {
			t.Fatal("crossed identity returned")
		}
		code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
		_, err = r.Admit(ctx, s)
		code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	if m.creates != 2 || m.replaces != 0 {
		t.Fatal("crossed records repaired or created")
	}
}

func TestOwnerRepositoryRejectsMixedKeysAndCorruptionWithoutEffects(t *testing.T) {
	r, m, s := ownerFixture(t)
	for _, change := range []func(*domain.Identity){
		func(i *domain.Identity) { i.Scope = "" },
		func(i *domain.Identity) { i.Scope = "task" },
		func(i *domain.Identity) { i.ProfileID = "" },
		func(i *domain.Identity) { i.ComputerID = "" },
		func(i *domain.Identity) { i.SessionID = "session" },
		func(i *domain.Identity) { i.TaskID = "task" },
		func(i *domain.Identity) { i.TaskEpoch = 1 },
		func(i *domain.Identity) { i.ParticipantID = "participant" },
	} {
		id := s.Binding().Identity
		change(&id)
		key, err := recordKey(id)
		if key != "" {
			t.Fatal("invalid identity got a key")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
		got, err := r.Load(context.Background(), id)
		if got != nil {
			t.Fatal("invalid identity loaded")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
	}
	if m.reads != 0 || m.checks != 0 || m.creates != 0 || m.replaces != 0 {
		t.Fatal("invalid identity reached storage")
	}
	admitted(t, r, s)
	key, _ := recordKey(s.Binding().Identity)
	raw := bytes.Clone(m.files[key])
	m.files[key] = bytes.Replace(raw, []byte(`"computerGeneration":7`), []byte(`"computerGeneration":7.0`), 1)
	got, err := r.Load(context.Background(), s.Binding().Identity)
	if got != nil {
		t.Fatal("corrupt owner record returned")
	}
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	_, err = r.Admit(context.Background(), s)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	if m.creates != 1 || m.replaces != 0 || bytes.Equal(m.files[key], raw) {
		t.Fatal("corrupt owner record repaired/readmitted")
	}
}
