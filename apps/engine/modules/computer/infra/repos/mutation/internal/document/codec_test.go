package document

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
)

func fixture() *mutation.State {
	b := mutation.Binding{
		Identity: mutation.Identity{
			OperationID:   "op",
			OwnerID:       "owner",
			SessionID:     "session",
			TaskID:        "task",
			TaskEpoch:     7,
			ParticipantID: "participant",
		},
		WorkspaceID:   "work",
		RequestDigest: strings.Repeat("a", 64),
	}
	s, err := mutation.NewPrepared(b)
	if err != nil {
		panic(err)
	}
	return s
}

func completed(t *testing.T, s *mutation.State) *mutation.State {
	t.Helper()
	r, err := s.Complete(mutation.Receipt{
		Operation:    mutation.WriteKind,
		RelativePath: "file.md",
		Bytes:        12,
		AfterSHA256:  strings.Repeat("b", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func code(t *testing.T, err error, want string) {
	t.Helper()
	var f *fault.Failure
	if !errors.As(err, &f) || f.Code != want {
		t.Fatalf("got %v, want %s", err, want)
	}
}

// connectorV3Fixture is a prepared connector edit.
func connectorV3Fixture(t *testing.T) *mutation.State {
	t.Helper()
	b := mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeConnector,
			OperationID: "op",
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "file.md",
		RequestDigest:      strings.Repeat("a", 64),
		Connector: mutation.ConnectorOrigin{
			Client:              identity.ChatGPT,
			BuildID:             "build",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: 2,
			SessionID:           "session",
			TaskID:              "task",
			ParticipantID:       "participant",
			TurnID:              "turn",
			CallID:              "call",
			TaskEpoch:           3,
			Generation:          4,
			Operation:           mutation.WriteKind,
		},
	}
	s, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// journals are the three record formats an edit is journaled in.
func journals(t *testing.T) map[string]func() *mutation.State {
	return map[string]func() *mutation.State{
		"task":      fixture,
		"owner":     func() *mutation.State { return ownerFixture(t) },
		"connector": func() *mutation.State { return connectorV3Fixture(t) },
	}
}

func ownerFixture(t *testing.T) *mutation.State {
	t.Helper()
	b := mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: "op",
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "file.md",
		RequestDigest:      strings.Repeat("a", 64),
	}
	s, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestV1PreparedAndCompletedExactBytes(t *testing.T) {
	s := fixture()
	want := `{"schemaVersion":1,"kind":"workspace_mutation","record":{"identity":{"operationId":"op","ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":7,"participantId":"participant"},"workspaceId":"work","requestDigest":"` + strings.Repeat("a", 64) + `","phase":"prepared","outcome":null}}` + "\n"
	raw, err := Encode(s)
	if err != nil || string(raw) != want {
		t.Fatalf("prepared bytes: %q %v", raw, err)
	}
	key, err := RecordKey(s.Binding().Identity)
	digest := sha256.Sum256([]byte(`["op","owner","session","task",7,"participant"]`))
	if err != nil || key != hex.EncodeToString(digest[:])+".json" {
		t.Fatal("identity filename changed")
	}
	state, err := Decode(raw)
	if err != nil || state.Binding() != s.Binding() || state.Phase() != mutation.Prepared {
		t.Fatal(err)
	}
	final := completed(t, s)
	raw, err = Encode(final)
	receipt := `{"receipt":{"kind":"workspace.mutation","operation":"write","relativePath":"file.md","bytes":12,"replacements":0,"beforeSha256":null,"afterSha256":"` + strings.Repeat("b", 64) + `"}}`
	want = strings.Replace(want, `"phase":"prepared","outcome":null`, `"phase":"completed","outcome":`+receipt, 1)
	if err != nil || string(raw) != want {
		t.Fatalf("completed bytes: %q %v", raw, err)
	}
	if _, err = Decode(raw); err != nil {
		t.Fatal(err)
	}
}

func TestV1FailureVocabularyAndGoOnlyLimits(t *testing.T) {
	s := fixture()
	for _, f := range []mutation.Failure{{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
	}, {
		Code:   "WORKSPACE_NOT_FOUND",
		Source: "native-workspace",
	}, {
		Code:   "AUTHORITY_EXPIRED",
		Source: "task-grant",
	}} {
		next, err := s.Refuse(f)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := Encode(next)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(raw)
		if err != nil || *got.Failure() != f {
			t.Fatal("failure converted", err)
		}
	}
	for _, f := range []mutation.Failure{{
		Code:   "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		Source: "authority-store",
	}, {
		Code:   "AUTHORITY_EXPIRED",
		Source: "authority-store",
	}} {
		next, err := s.Refuse(f)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Encode(next)
		code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
	}
}

func TestJSUnicodeControlAndLiteralEscapeCompatibility(t *testing.T) {
	s := fixture()
	b := s.Binding()
	b.Identity.OperationID = "<>&😀\u2028\u2029\x00\b\f\n\r\t\\u2028"
	b.WorkspaceID = "<>&😀\u2028\\u2029"
	next, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(next)
	if err != nil {
		t.Fatal(err)
	}
	quoted := quoteJS(b.Identity.OperationID)
	if !bytes.Contains(raw, []byte(quoted)) || bytes.Contains(raw, []byte(`\u003c`)) || !bytes.Contains(raw, []byte(`\\u2028`)) {
		t.Fatalf("escaping changed: %q", raw)
	}
	got, err := Decode(raw)
	if err != nil || got.Binding() != b {
		t.Fatal("unicode roundtrip", err)
	}
	key, err := RecordKey(b.Identity)
	expected := "[" + quoted + `,"owner","session","task",7,"participant"]`
	digest := sha256.Sum256([]byte(expected))
	if err != nil || key != hex.EncodeToString(digest[:])+".json" {
		t.Fatal("unicode key changed")
	}
}

func TestCanonicalCorruptionAndNoFormatConversion(t *testing.T) {
	s := fixture()
	raw, _ := Encode(s)
	cases := [][]byte{
		bytes.TrimSpace(raw),
		append(bytes.Clone(raw), byte(' ')),
		[]byte(strings.Replace(string(raw), `"schemaVersion":1`, `"schemaVersion":2`, 1)),
		[]byte(strings.Replace(string(raw), `"schemaVersion":1`, `"schemaVersion":1,"schemaVersion":1`, 1)),
		[]byte(strings.Replace(string(raw), `"ownerId":"owner"`, `"ownerId":"\ud800"`, 1)),
		[]byte(strings.Replace(string(raw), `"taskEpoch":7`, `"taskEpoch":7.0`, 1)),
		[]byte(strings.Replace(string(raw), `"taskEpoch":7`, `"taskEpoch":9007199254740992`, 1)),
		[]byte(strings.Replace(string(raw), `"outcome":null`, `"outcome":{}`, 1)),
		[]byte(strings.Replace(string(raw), `"ownerId":"owner"`, `"ownerId":"owner","extra":true`, 1)),
		bytes.Repeat([]byte("x"), MaxRecordBytes+1),
		[]byte{0xff},
	}
	for n, candidate := range cases {
		if got, err := Decode(candidate); err == nil || got != nil {
			t.Fatalf("case %d accepted corruption", n)
		}
	}
}

func TestConnectorV3FullConnectorGeneration(t *testing.T) {
	for _, generation := range []uint64{1, 9007199254740993, ^uint64(0)} {
		t.Run(strconv.FormatUint(generation, 10), func(t *testing.T) {
			original := connectorV3Fixture(t)
			b := original.Binding()
			b.Connector.ConnectorGeneration = generation
			prepared, err := mutation.NewPrepared(b)
			if err != nil {
				t.Fatal("valid wire connector generation refused", err)
			}
			raw, err := Encode(prepared)
			if err != nil || !bytes.Contains(raw, []byte(`"connectorGeneration":"`+strconv.FormatUint(generation, 10)+`"`)) {
				t.Fatalf("generation not stored as exact decimal: %s %v", raw, err)
			}
			got, err := Decode(raw)
			if err != nil || got == nil || got.Binding() != b {
				t.Fatal("generation changed during roundtrip", err)
			}
		})
	}
}

func TestConnectorV3CanonicalFixtureAndLegacyNamespaces(t *testing.T) {
	connector := connectorV3Fixture(t)
	task := fixture()
	owner := ownerFixture(t)
	digest := strings.Repeat("a", 64)
	cases := []struct {
		name     string
		state    *mutation.State
		raw      string
		keyInput string
	}{
		{"v1", task, `{"schemaVersion":1,"kind":"workspace_mutation","record":{"identity":{"operationId":"op","ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":7,"participantId":"participant"},"workspaceId":"work","requestDigest":"` + digest + `","phase":"prepared","outcome":null}}` + "\n", `["op","owner","session","task",7,"participant"]`},
		{"v2", owner, `{"schemaVersion":2,"kind":"workspace_owner_mutation","record":{"identity":{"scope":"owner-settings","operationId":"op","ownerId":"owner","profileId":"profile","computerId":"computer"},"computerGeneration":7,"workspaceId":"work","relativePath":"file.md","requestDigest":"` + digest + `","phase":"prepared","outcome":null}}` + "\n", `["owner-settings-v2","op","owner","profile","computer"]`},
		{"v3", connector, `{"schemaVersion":3,"kind":"workspace_connector_mutation","record":{"identity":{"scope":"external-connector","operationId":"op","ownerId":"owner","profileId":"profile","computerId":"computer"},"computerGeneration":7,"workspaceId":"work","relativePath":"file.md","origin":{"buildId":"build","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"2","sessionId":"session","taskId":"task","participantId":"participant","turnId":"turn","callId":"call","taskEpoch":3,"generation":4,"operation":"write"},"requestDigest":"` + digest + `","phase":"prepared","outcome":null}}` + "\n", `["external-connector-v3","op","owner","profile","computer"]`},
	}
	keys := make(map[string]bool)
	for _, v := range cases {
		t.Run(v.name, func(t *testing.T) {
			raw, err := Encode(v.state)
			if err != nil || string(raw) != v.raw {
				t.Fatalf("canonical bytes changed: %q %v", raw, err)
			}
			got, err := Decode([]byte(v.raw))
			if err != nil || got == nil || got.Binding() != v.state.Binding() || got.Phase() != mutation.Prepared {
				t.Fatal("canonical fixture rejected", err)
			}
			key, err := RecordKey(v.state.Binding().Identity)
			hash := sha256.Sum256([]byte(v.keyInput))
			if err != nil || key != hex.EncodeToString(hash[:])+".json" {
				t.Fatalf("wrong stable key: %q %v", key, err)
			}
			if keys[key] {
				t.Fatal("v1/v2/v3 namespaces overlap")
			}
			keys[key] = true
		})
	}
	base, err := RecordKey(connector.Binding().Identity)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*mutation.Identity){
		"operation": func(i *mutation.Identity) { i.OperationID += "2" },
		"owner":     func(i *mutation.Identity) { i.OwnerID += "2" },
		"profile":   func(i *mutation.Identity) { i.ProfileID += "2" },
		"computer":  func(i *mutation.Identity) { i.ComputerID += "2" },
	} {
		t.Run(name, func(t *testing.T) {
			i := connector.Binding().Identity
			change(&i)
			key, err := RecordKey(i)
			if err != nil || key == base {
				t.Fatal("stable identity dimension omitted", err)
			}
		})
	}
}

func TestConnectorV3RoundTripPhases(t *testing.T) {
	original := connectorV3Fixture(t)
	for _, kind := range []mutation.Kind{mutation.WriteKind, mutation.EditKind, mutation.RemoveKind} {
		t.Run(string(kind), func(t *testing.T) {
			b := original.Binding()
			b.Connector.Operation = kind
			prepared, err := mutation.NewPrepared(b)
			if err != nil {
				t.Fatal(err)
			}
			before := strings.Repeat("c", 64)
			receipt := mutation.Receipt{
				Operation:    kind,
				RelativePath: b.RelativePath,
				Bytes:        12,
				AfterSHA256:  strings.Repeat("b", 64),
			}
			if kind == mutation.EditKind {
				receipt.BeforeSHA256 = &before
				receipt.Replacements = 1
			}
			if kind == mutation.RemoveKind {
				receipt.BeforeSHA256 = &before
				receipt.AfterSHA256 = ""
				receipt.Bytes = 0
			}
			final, err := prepared.Complete(receipt)
			if err != nil {
				t.Fatal(err)
			}
			failed, err := prepared.Refuse(mutation.Failure{
				Code:   "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
				Source: "authority-store",
			})
			if err != nil {
				t.Fatal(err)
			}
			unknown, err := prepared.Refuse(mutation.Failure{
				Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
				Source: "operation-store",
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, state := range []*mutation.State{prepared, final, failed, unknown} {
				t.Run(string(state.Phase()), func(t *testing.T) {
					raw, err := Encode(state)
					if err != nil {
						t.Fatal(err)
					}
					got, err := Decode(raw)
					if err != nil || got == nil || got.Binding() != b || got.Phase() != state.Phase() {
						t.Fatal("roundtrip changed binding/phase", err)
					}
					if _, err := state.Apply(*got); err != nil {
						t.Fatal("roundtrip changed receipt/failure", err)
					}
					again, err := Encode(got)
					if err != nil || !bytes.Equal(raw, again) {
						t.Fatal("roundtrip changed canonical bytes", err)
					}
				})
			}
		})
	}
}

func TestConnectorV3RejectsMissingMixedAndCorruptRaw(t *testing.T) {
	s := connectorV3Fixture(t)
	raw, err := Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	origin := `"origin":{"buildId":"build","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"2","sessionId":"session","taskId":"task","participantId":"participant","turnId":"turn","callId":"call","taskEpoch":3,"generation":4,"operation":"write"}`
	for name, pair := range map[string][2]string{
		"missing-origin":                    {origin + ",", ""},
		"null-origin":                       {origin, `"origin":null`},
		"empty-origin":                      {origin, `"origin":{}`},
		"missing-origin-field":              {`"callId":"call",`, ""},
		"empty-id":                          {`"callId":"call"`, `"callId":""`},
		"oversized-id":                      {`"buildId":"build"`, `"buildId":"` + strings.Repeat("x", 121) + `"`},
		"zero-connector-generation":         {`"connectorGeneration":"2"`, `"connectorGeneration":"0"`},
		"overflow-connector-generation":     {`"connectorGeneration":"2"`, `"connectorGeneration":"18446744073709551616"`},
		"number-connector-generation":       {`"connectorGeneration":"2"`, `"connectorGeneration":2`},
		"noncanonical-connector-generation": {`"connectorGeneration":"2"`, `"connectorGeneration":"02"`},
		"unsafe-number":                     {`"taskEpoch":3`, `"taskEpoch":9007199254740992`},
		"fraction":                          {`"generation":4`, `"generation":4.5`},
		"unsupported-operation":             {`"operation":"write"`, `"operation":"read"`},
		"legacy-session":                    {`"scope":"external-connector"`, `"scope":"external-connector","sessionId":"session"`},
		"legacy-task":                       {`"scope":"external-connector"`, `"scope":"external-connector","taskId":"task"`},
		"legacy-epoch":                      {`"scope":"external-connector"`, `"scope":"external-connector","taskEpoch":0`},
		"legacy-participant":                {`"scope":"external-connector"`, `"scope":"external-connector","participantId":"participant"`},
		"wrong-scope":                       {`"scope":"external-connector"`, `"scope":"owner-settings"`},
		"wrong-version":                     {`"schemaVersion":3`, `"schemaVersion":2`},
		"wrong-kind":                        {`"kind":"workspace_connector_mutation"`, `"kind":"workspace_owner_mutation"`},
		"unknown-origin-field":              {`"callId":"call"`, `"callId":"call","extra":true`},
		"duplicate":                         {`"callId":"call"`, `"callId":"call","callId":"call"`},
		"surrogate":                         {`"callId":"call"`, `"callId":"\ud800"`},
	} {
		t.Run(name, func(t *testing.T) {
			if !bytes.Contains(raw, []byte(pair[0])) {
				t.Fatal("corruption target absent")
			}
			got, err := Decode(bytes.Replace(raw, []byte(pair[0]), []byte(pair[1]), 1))
			if got != nil {
				t.Fatal("corrupt record returned")
			}
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
	for name, candidate := range map[string][]byte{
		"no-newline":     bytes.TrimSuffix(raw, []byte("\n")),
		"trailing-value": append(bytes.Clone(raw), []byte("{}")...),
		"invalid-utf8":   {0xff},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Decode(candidate)
			if got != nil {
				t.Fatal("raw corruption returned")
			}
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
	// A completed record must bind both receipt operation and target.
	final := completed(t, s)
	finalRaw, err := Encode(final)
	if err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2]string{
		"receipt-kind": {`"kind":"workspace.mutation","operation":"write"`, `"kind":"workspace.mutation","operation":"edit"`},
		"receipt-path": {`"operation":"write","relativePath":"file.md"`, `"operation":"write","relativePath":"other.md"`},
	} {
		t.Run(name, func(t *testing.T) {
			if !bytes.Contains(finalRaw, []byte(pair[0])) {
				t.Fatal("receipt corruption target absent")
			}
			got, err := Decode(bytes.Replace(finalRaw, []byte(pair[0]), []byte(pair[1]), 1))
			if got != nil {
				t.Fatal("mismatched receipt returned")
			}
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
	task := fixture()
	owner := ownerFixture(t)
	for _, legacy := range []*mutation.State{task, owner} {
		legacyRaw, err := Encode(legacy)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{origin, `"origin":{}`, `"origin":null`} {
			candidate := bytes.Replace(legacyRaw, []byte(`"requestDigest":`), []byte(value+`,"requestDigest":`), 1)
			got, err := Decode(candidate)
			if got != nil {
				t.Fatal("legacy byte contract accepted origin")
			}
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		}
	}
}

// The kind a decoder is chosen by is read off the canonical line. A line that
// says it any other way reaches no decoder or is refused by the one it reaches.
func TestRecordKindIsReadFromTheCanonicalLine(t *testing.T) {
	prepared := connectorV3Fixture(t)
	raw, err := Encode(prepared)
	if err != nil {
		t.Fatal(err)
	}
	if version, kind := Declared(raw); version != 3 || kind != "workspace_connector_mutation" {
		t.Fatalf("declared %d %q", version, kind)
	}
	for name, respelled := range map[string][]byte{
		"space":          bytes.Replace(raw, []byte(`{"`), []byte(`{ "`), 1),
		"other-order":    bytes.Replace(raw, []byte(`"schemaVersion":3,"kind":"workspace_connector_mutation"`), []byte(`"kind":"workspace_connector_mutation","schemaVersion":3`), 1),
		"padded-version": bytes.Replace(raw, []byte(`:3,`), []byte(`:03,`), 1),
		"second-kind":    bytes.Replace(raw, []byte(`,"record":`), []byte(`,"kind":"workspace_mutation","record":`), 1),
		"trailing":       append(bytes.Clone(raw), '{', '}'),
		"cut":            raw[:20],
		"empty":          nil,
	} {
		if state, err := Decode(respelled); err == nil || state != nil {
			t.Fatalf("%s was decoded", name)
		}
	}
}

// The release after this one stores the code itself; this one reads it in the
// formats that will carry it.
func TestRecordsOfTheNextReleaseAreRead(t *testing.T) {
	for name, open := range journals(t) {
		t.Run(name, func(t *testing.T) {
			prepared := open()
			final, err := prepared.Refuse(mutation.Failure{
				Code:   "WORKSPACE_METADATA_NOT_KEPT",
				Source: "native-workspace",
			})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := Encode(final)
			if name == "task" {
				// The first format keeps the vocabulary of the desktop it came from.
				if err == nil {
					t.Fatal("the task record widened")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			read, err := Decode(raw)
			if err != nil || read.Failure().Code != "WORKSPACE_METADATA_NOT_KEPT" {
				t.Fatal(read, err)
			}
		})
	}
}

func TestOwnerV2ExactBytesAndDomainSeparatedKey(t *testing.T) {
	s := ownerFixture(t)
	want := `{"schemaVersion":2,"kind":"workspace_owner_mutation","record":{"identity":{"scope":"owner-settings","operationId":"op","ownerId":"owner","profileId":"profile","computerId":"computer"},"computerGeneration":7,"workspaceId":"work","relativePath":"file.md","requestDigest":"` + strings.Repeat("a", 64) + `","phase":"prepared","outcome":null}}` + "\n"
	raw, err := Encode(s)
	if err != nil || string(raw) != want {
		t.Fatalf("owner prepared bytes: %q %v", raw, err)
	}
	key, err := RecordKey(s.Binding().Identity)
	digest := sha256.Sum256([]byte(`["owner-settings-v2","op","owner","profile","computer"]`))
	if err != nil || key != hex.EncodeToString(digest[:])+".json" {
		t.Fatal("owner key domain or identity changed")
	}
	task := fixture()
	taskKey, err := RecordKey(task.Binding().Identity)
	if err != nil || key == taskKey {
		t.Fatal("owner key overlaps task key")
	}
	for _, change := range []func(*mutation.Identity){
		func(i *mutation.Identity) { i.OperationID = "other" },
		func(i *mutation.Identity) { i.OwnerID = "other" },
		func(i *mutation.Identity) { i.ProfileID = "other" },
		func(i *mutation.Identity) { i.ComputerID = "other" },
	} {
		i := s.Binding().Identity
		change(&i)
		changed, err := RecordKey(i)
		if err != nil || changed == key {
			t.Fatal("owner identity dimension absent from key")
		}
	}
	for _, generation := range []uint64{0, mutation.MaxSafeInteger} {
		b := s.Binding()
		b.ComputerGeneration = generation
		next, err := mutation.NewPrepared(b)
		if err != nil {
			t.Fatal(err)
		}
		changed, err := RecordKey(next.Binding().Identity)
		if err != nil || changed != key {
			t.Fatal("generation acquired a fresh key")
		}
	}
}

func TestOwnerV2RoundTripAllPhasesAndGenerations(t *testing.T) {
	s := ownerFixture(t)
	for _, generation := range []uint64{0, 7, mutation.MaxSafeInteger} {
		b := s.Binding()
		b.ComputerGeneration = generation
		prepared, err := mutation.NewPrepared(b)
		if err != nil {
			t.Fatal(err)
		}
		failed, err := prepared.Refuse(mutation.Failure{
			Code:   "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
			Source: "authority-store",
		})
		if err != nil {
			t.Fatal(err)
		}
		unknown, err := prepared.Refuse(mutation.Failure{
			Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
			Source: "operation-store",
		})
		if err != nil {
			t.Fatal(err)
		}
		write := completed(t, prepared)
		before := strings.Repeat("c", 64)
		edit, err := prepared.Complete(mutation.Receipt{
			Operation:    mutation.EditKind,
			RelativePath: "file.md",
			Bytes:        mutation.MaxBytes,
			Replacements: mutation.MaxEdits,
			BeforeSHA256: &before,
			AfterSHA256:  strings.Repeat("b", 64),
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, state := range []*mutation.State{prepared, write, edit, failed, unknown} {
			raw, err := Encode(state)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Decode(raw)
			if err != nil || got.Binding() != b || got.Phase() != state.Phase() {
				t.Fatal("owner roundtrip lost binding/phase", err)
			}
			if _, err = state.Apply(*got); err != nil {
				t.Fatal("roundtrip changed receipt/failure", err)
			}
			again, err := Encode(got)
			if err != nil || !bytes.Equal(raw, again) {
				t.Fatal("owner bytes not canonical", err)
			}
		}
	}
}

func TestOwnerV2BoundedClassifiedFailuresOnly(t *testing.T) {
	s := ownerFixture(t)
	// These are classified codes/sources, never an open diagnostic string. Domain
	// Rehydrate remains the single owner of allowed combinations and unknown phases.
	codes := []string{"WORKSPACE_INVALID_REQUEST", "WORKSPACE_POLICY_TOO_LARGE", "WORKSPACE_MUTATION_CANCELLED", "WORKSPACE_HELPER_UNTRUSTED", "WORKSPACE_INTERPRETER_UNTRUSTED", "WORKSPACE_PATH_REFUSED", "WORKSPACE_ROOT_CHANGED", "WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_A_FILE", "WORKSPACE_FILE_TOO_LARGE", "WORKSPACE_MUTATION_CONFLICT", "WORKSPACE_NOT_TEXT", "WORKSPACE_EDIT_NO_MATCH", "WORKSPACE_EDIT_NOT_UNIQUE", "WORKSPACE_EDIT_OVERLAP", "WORKSPACE_HELPER_FAILED", "WORKSPACE_METADATA_NOT_KEPT", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "COMPUTER_PARTICIPANT_NOT_FOUND", "COMPUTER_APPROVAL_NOT_FOUND", "AUTHORITY_OWNER_MISMATCH", "AUTHORITY_TASK_MISMATCH", "AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_EXPIRED", "AUTHORITY_INFLATION_DENIED", "AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED", "AUTHORITY_NETWORK_DENIED", "AUTHORITY_COMMAND_DENIED", "AUTHORITY_MUTATION_OWNERSHIP_DENIED"}
	sources := []string{"native-workspace", "operation-store", "computer-approval", "task-admission", "task-grant", "owner-restriction", "role", "computer-policy", "native-host", "authority-store"}
	for _, code := range codes {
		for _, source := range sources {
			f := mutation.Failure{
				Code:   code,
				Source: source,
			}
			next, err := s.Refuse(f)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := Encode(next)
			if err != nil {
				t.Fatal("classified owner failure refused", err)
			}
			got, err := Decode(raw)
			if err != nil || got.Phase() != mutation.Failed || *got.Failure() != f {
				t.Fatal("classified failure converted", err)
			}
		}
	}
	for _, source := range []string{"native-workspace", "operation-store"} {
		next, err := s.Refuse(mutation.Failure{
			Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
			Source: source,
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := Encode(next)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(raw)
		if err != nil || got.Phase() != mutation.OutcomeUnknown || *got.Failure() != *next.Failure() {
			t.Fatal("unknown failure converted", err)
		}
	}
	for _, f := range []mutation.Failure{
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
	s := ownerFixture(t)
	b := s.Binding()
	b.Identity.OperationID = "<>&😀\u2028\u2029\x00\b\f\n\r\t\\u2028"
	b.Identity.OwnerID = strings.Repeat("😀", 80)
	b.Identity.ProfileID = strings.Repeat("x", 160)
	b.Identity.ComputerID = "😀\\u2029"
	b.WorkspaceID = "<>&😀\u2028\\u2029"
	next, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(next)
	if err != nil || !bytes.Contains(raw, []byte(quoteJS(b.Identity.OperationID))) || bytes.Contains(raw, []byte(`\u003c`)) {
		t.Fatalf("owner Unicode encoding: %q %v", raw, err)
	}
	got, err := Decode(raw)
	if err != nil || got.Binding() != b {
		t.Fatal("owner Unicode roundtrip", err)
	}
	key, err := RecordKey(b.Identity)
	i := b.Identity
	expected := `["owner-settings-v2",` + quoteJS(i.OperationID) + "," + quoteJS(i.OwnerID) + "," + quoteJS(i.ProfileID) + "," + quoteJS(i.ComputerID) + "]"
	digest := sha256.Sum256([]byte(expected))
	if err != nil || key != hex.EncodeToString(digest[:])+".json" {
		t.Fatal("owner Unicode key changed")
	}
}

func TestOwnerV2RejectsNoncanonicalMixedMissingAndOversizedRecords(t *testing.T) {
	s := ownerFixture(t)
	raw, err := Encode(s)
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
	cases["oversized"] = strings.Repeat("x", MaxRecordBytes+1)
	cases["invalid-utf8"] = string([]byte{0xff})
	cases["empty"] = ""
	for name, candidate := range cases {
		t.Run(name, func(t *testing.T) {
			if candidate == canonical {
				t.Fatal("corruption fixture did not change the valid record")
			}
			got, err := Decode([]byte(candidate))
			if got != nil {
				t.Fatal("corrupt owner record returned")
			}
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
}

func TestOwnerV2RejectsImpossibleOutcomesAndRawDiagnostics(t *testing.T) {
	s := ownerFixture(t)
	failed, err := s.Refuse(mutation.Failure{
		Code:   "AUTHORITY_EXPIRED",
		Source: "authority-store",
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(failed)
	if err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []struct {
		from string
		to   string
	}{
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
		got, err := Decode(candidate)
		if got != nil {
			t.Fatal("impossible outcome returned")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	final := completed(t, s)
	raw, err = Encode(final)
	if err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []struct {
		from string
		to   string
	}{
		{`"kind":"workspace.mutation"`, `"kind":"raw"`},
		{`"bytes":12`, `"bytes":8388609`},
		{`"replacements":0`, `"replacements":257`},
		{`"beforeSha256":null`, `"beforeSha256":"bad"`},
		{`"relativePath":"file.md"`, `"relativePath":"` + strings.Repeat("x", 4097) + `"`},
		{`"receipt":{`, `"code":"AUTHORITY_EXPIRED","source":"authority-store","receipt":{`},
	} {
		got, err := Decode(bytes.Replace(raw, []byte(replacement.from), []byte(replacement.to), 1))
		if got != nil {
			t.Fatal("invalid owner receipt returned")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	}
}

func TestV1RejectsEveryOwnerV2FieldAndEnvelope(t *testing.T) {
	s := fixture()
	raw, err := Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"scope":""`, `"scope":"task"`, `"scope":"owner-settings"`, `"profileId":""`, `"computerId":""`} {
		candidate := bytes.Replace(raw, []byte(`"operationId":"op"`), []byte(part+`,"operationId":"op"`), 1)
		got, err := Decode(candidate)
		if got != nil {
			t.Fatal("v1 accepted owner identity field")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	for _, replacement := range []struct {
		from string
		to   string
	}{
		{`"workspaceId":`, `"computerGeneration":0,"workspaceId":`},
		{`"schemaVersion":1,"kind":"workspace_mutation"`, `"schemaVersion":2,"kind":"workspace_owner_mutation"`},
	} {
		got, err := Decode(bytes.Replace(raw, []byte(replacement.from), []byte(replacement.to), 1))
		if got != nil {
			t.Fatal("v1 converted to owner format")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	}
}

func TestOwnerTargetRequiredInEveryJournalPhase(t *testing.T) {
	prepared := ownerFixture(t)
	failed, _ := prepared.Refuse(mutation.Failure{
		Code:   "WORKSPACE_MUTATION_CONFLICT",
		Source: "native-workspace",
	})
	unknown, _ := prepared.Refuse(mutation.Failure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "native-workspace",
	})
	for _, record := range []*mutation.State{prepared, failed, unknown, completed(t, prepared)} {
		raw, err := Encode(record)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{
			strings.Replace(string(raw), `"relativePath":"file.md",`, "", 1),
			strings.Replace(string(raw), `"relativePath":"file.md"`, `"relativePath":"../escape"`, 1),
			strings.Replace(string(raw), `"relativePath":"file.md"`, `"relativePath":null`, 1),
		} {
			if got, err := Decode([]byte(bad)); got != nil || err == nil {
				t.Fatal("unbound target decoded")
			}
		}
	}
	// A different target still collides with the original operation key.
	b := prepared.Binding()
	b.RelativePath = "other.md"
	next, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := RecordKey(prepared.Binding().Identity)
	other, _ := RecordKey(next.Binding().Identity)
	if key != other {
		t.Fatal("changed target acquired a new key")
	}
}

func TestConnectorEditClientEncoding(t *testing.T) {
	old := connectorV3Fixture(t)
	legacy, err := Encode(old)
	if err != nil || bytes.Contains(legacy, []byte(`"client"`)) {
		t.Fatal("changed the original edit", err)
	}
	for _, owner := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		binding := old.Binding()
		binding.Connector.Client = owner
		state, err := mutation.NewPrepared(binding)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := Encode(state)
		if err != nil || bytes.Equal(legacy, raw) != (owner == identity.ChatGPT) {
			t.Fatal(owner, err)
		}
		got, err := Decode(raw)
		if err != nil || got.Binding() != binding {
			t.Fatal("lost edit owner", owner, err)
		}
		if owner == identity.ClaudeLocal {
			for _, name := range []string{"other", "", "chatgpt"} {
				if _, err := Decode(bytes.Replace(raw, []byte(owner), []byte(name), 1)); err == nil {
					t.Fatal("accepted noncanonical client", name)
				}
			}
		}
	}
}
