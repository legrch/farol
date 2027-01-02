//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// retiredRecords are the five kinds as the removed self-test wrote them, taken
// from its encoders before they went, with the file edit one of its runs made.
func retiredRecords(t *testing.T) []settledBytes {
	t.Helper()
	golden, err := os.ReadFile(filepath.Join("testdata", "retired.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var out []settledBytes
	for _, line := range bytes.SplitAfter(golden, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		key, raw, found := bytes.Cut(line, []byte(" "))
		if !found {
			t.Fatal("golden line")
		}
		out = append(out, settledBytes{
			key: string(key),
			raw: raw,
		})
	}
	return out
}

func retiredSelection() SettledSelection {
	return SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
}

func recordsOfVersion(t *testing.T, records []settledBytes, version string) []settledBytes {
	t.Helper()
	var out []settledBytes
	for _, record := range records {
		if bytes.HasPrefix(record.raw, []byte(`{"schemaVersion":`+version+`,`)) {
			out = append(out, record)
		}
	}
	if len(out) == 0 {
		t.Fatal("no golden record of version", version)
	}
	return out
}

func ownerEdit(t *testing.T, operation string) *mutation.State {
	t.Helper()
	state, err := mutation.NewPrepared(mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: operation,
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "note.md",
		RequestDigest:      strings.Repeat("c", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func storedBytes(t *testing.T, root Root, records []settledBytes) {
	t.Helper()
	for _, record := range records {
		got, err := os.ReadFile(filepath.Join(root.Path, "mutations", record.key))
		if err != nil || !bytes.Equal(got, record.raw) {
			t.Fatal("retained record changed", record.key, err)
		}
	}
}

func TestRetiredRecordsStartReopenAndAdmit(t *testing.T) {
	_, ordinary := settledHistoryFixture(t, 30)
	records := append(retiredRecords(t), ordinary...)
	for _, version := range []string{"7", "8", "9", "10", "11"} {
		recordsOfVersion(t, records, version)
	}
	root := settledNativeFixtureForRecords(t, records)
	for n, operation := range []string{"after-first-start", "after-reopen"} {
		r, err := New(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		unknown, err := r.FreshHistory(context.Background(), true, retiredSelection())
		if err != nil || unknown {
			t.Fatal(n, "retired records changed the start", unknown, err)
		}
		if writes := r.UnsettledWrites(); len(writes) != 0 {
			t.Fatal(n, "a retired record was listed as an unsettled write", writes)
		}
		admitted, err := r.AdmitMutation(context.Background(), ownerEdit(t, operation))
		if err != nil || admitted.Status != repoport.MutationAdmitted {
			t.Fatal(n, "new mutation", admitted.Status, err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		storedBytes(t, root, records)
	}
}

// Each kind alone passes over, whatever it needed beside it before: a cleanup
// without its creation, a settling marker without its run.
func TestRetiredRecordsNeedNoOtherRecord(t *testing.T) {
	for _, version := range []string{"7", "8", "9", "10", "11"} {
		for _, record := range recordsOfVersion(t, retiredRecords(t), version) {
			unknown, err := qualifyFreshProcessHistory([]settledBytes{record}, retiredSelection())
			if err != nil || unknown {
				t.Fatal(version, unknown, err)
			}
		}
	}
}

func TestRetiredRecordsDamagedOrUnknownStillRefuseTheStart(t *testing.T) {
	const refused = "COMPUTER_MUTATION_STORE_NOT_PRESERVED"
	for _, version := range []string{"7", "8", "9", "10", "11"} {
		record := recordsOfVersion(t, retiredRecords(t), version)[0]
		foreign := retiredSelection()
		foreign.OwnerID = "other"
		_, err := qualifyFreshProcessHistory([]settledBytes{record}, foreign)
		code(t, err, refused)
		header := []byte(`{"schemaVersion":` + version + `,`)
		for name, damaged := range map[string]settledBytes{
			"truncated":       {record.key, record.raw[:len(record.raw)-2]},
			"trailing":        {record.key, append(slices.Clone(record.raw), ' ')},
			"spaced":          {record.key, bytes.Replace(record.raw, []byte(`"record":{`), []byte(`"record": {`), 1)},
			"another field":   {record.key, bytes.Replace(record.raw, []byte(`,"record":`), []byte(`,"extra":1,"record":`), 1)},
			"another key":     {strings.Repeat("a", 64) + ".json", record.raw},
			"another owner":   {record.key, bytes.ReplaceAll(record.raw, []byte(`"ownerId":"owner"`), []byte(`"ownerId":"other"`))},
			"no identity":     {record.key, []byte(string(header) + `"kind":"` + retiredKinds[versionNumber(version)].kind + `","record":{}}` + "\n")},
			"another version": {record.key, bytes.Replace(record.raw, header, []byte(`{"schemaVersion":99,`), 1)},
			"another kind":    {record.key, bytes.Replace(record.raw, []byte(`workspace_owner_selftest_`), []byte(`workspace_owner_unknown_`), 1)},
		} {
			root := settledNativeFixtureForRecords(t, []settledBytes{damaged})
			r, err := New(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			_, err = r.InspectFreshProcesses(context.Background(), retiredSelection())
			if err == nil || err.Error() != refused {
				t.Fatal(version, name, err)
			}
			if _, err := r.FreshHistory(context.Background(), true, retiredSelection()); err == nil {
				t.Fatal(version, name, "a damaged record started")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			storedBytes(t, root, []settledBytes{damaged})
		}
	}
}

// Each kind names its identity in one place. The same identity in another place,
// or in two, is no record that Farol wrote, whatever its key says.
func TestARetiredIdentityStandsInItsOwnPlace(t *testing.T) {
	const identity = `{"scope":"owner-settings","operationId":"00000000-0000-4000-8000-000000000099","ownerId":"owner","profileId":"profile","computerId":"computer"}`
	shapes := map[int]string{
		ownIdentity:            `"identity":` + identity,
		creationIdentity:       `"creationIdentity":` + identity,
		creationRecordIdentity: `"creation":{"record":{"identity":` + identity + `}}`,
	}
	for version, known := range retiredKinds {
		line := func(places ...int) []byte {
			var body []string
			for _, place := range places {
				body = append(body, shapes[place])
			}
			return []byte(`{"schemaVersion":` + strconv.Itoa(int(version)) + `,"kind":"` + known.kind + `","record":{` + strings.Join(body, ",") + "}}\n")
		}
		if _, _, _, err := decodeRetired(line(known.place)); err != nil {
			t.Fatal(version, "its own place", err)
		}
		for place := range shapes {
			if place == known.place {
				continue
			}
			for name, raw := range map[string][]byte{
				"misplaced":     line(place),
				"in two places": line(known.place, place),
			} {
				_, _, _, err := decodeRetired(raw)
				if err == nil || err.Error() != "WORKSPACE_MUTATION_STATE_CORRUPT" {
					t.Error(version, place, name, err)
				}
			}
		}
	}
}

func versionNumber(version string) uint8 {
	for number := range retiredKinds {
		if strconv.Itoa(int(number)) == version {
			return number
		}
	}
	return 0
}

// A scratch record lies under the key of an ordinary owner edit. Its operation
// ID stays used: admission answers with a record of another binding, which the
// service refuses as an operation conflict, and nothing rewrites the record.
func TestRetiredScratchOperationStaysUsed(t *testing.T) {
	records := recordsOfVersion(t, retiredRecords(t), "7")
	r, root := freshStoreOver(t, retiredSelection(), records)
	for _, operation := range []string{"00000000-0000-4000-8000-000000000099", "00000000-0000-4000-8000-0000000000aa", "00000000-0000-4000-8000-0000000000cc"} {
		edit := ownerEdit(t, operation)
		admitted, err := r.AdmitMutation(context.Background(), edit)
		if err != nil || admitted.Status != repoport.MutationExisting || admitted.Record == nil {
			t.Fatal(operation, admitted.Status, err)
		}
		held := admitted.Record.Binding()
		if held.Identity != edit.Binding().Identity || held == edit.Binding() {
			t.Fatal(operation, "held binding", held)
		}
		loaded, err := r.LoadMutation(context.Background(), held.Identity)
		if err != nil || loaded == nil || loaded.Binding() != held {
			t.Fatal(operation, "load", err)
		}
		refused, err := loaded.Refuse(mutation.Failure{
			Code:   "WORKSPACE_MUTATION_CONFLICT",
			Source: "native-workspace",
		})
		if err != nil {
			t.Fatal(err)
		}
		code(t, r.SaveMutation(context.Background(), refused), "WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	storedBytes(t, root, records)
}

// The other four kinds have their own keys and never held an operation ID
// against an ordinary edit.
func TestRetiredRunAndMarkerHoldNoEditKey(t *testing.T) {
	var records []settledBytes
	for _, version := range []string{"8", "9", "10", "11"} {
		records = append(records, recordsOfVersion(t, retiredRecords(t), version)...)
	}
	r, root := freshStoreOver(t, retiredSelection(), records)
	for _, operation := range []string{"00000000-0000-4000-8000-000000000099", "00000000-0000-4000-8000-0000000000aa", "00000000-0000-4000-8000-0000000000cc"} {
		admitted, err := r.AdmitMutation(context.Background(), ownerEdit(t, operation))
		if err != nil || admitted.Status != repoport.MutationAdmitted {
			t.Fatal(operation, admitted.Status, err)
		}
	}
	storedBytes(t, root, records)
}
