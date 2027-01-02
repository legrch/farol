package session

import (
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

const contentBudget = 256 * 1024

// The rows were recorded from the TypeScript store this one replaced, and are
// frozen: an old profile holds what they hold. They hold lone surrogates, so
// the domain's Parse reads them.
func rows(t *testing.T, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile("../../../../../../../tests/fixtures/context-" + name + "-rows.json")
	if err != nil {
		t.Fatal(err)
	}
	value, ok := codec.Parse(data)
	if !ok {
		t.Fatalf("%s rows do not parse", name)
	}
	return members(value)
}

func members(value any) map[string]any {
	out := map[string]any{}
	object, _ := value.(codec.Object)
	for _, member := range object {
		out[member.Name] = member.Value
	}
	return out
}

func section(t *testing.T, document map[string]any, name string) []map[string]any {
	t.Helper()
	list, _ := document[name].([]any)
	if len(list) == 0 {
		t.Fatalf("no %s rows", name)
	}
	out := make([]map[string]any, len(list))
	for i, row := range list {
		out[i] = members(row)
	}
	return out
}

func str(value any) string {
	s, _ := value.(string)
	return s
}

func optional(value any) *string {
	if s, ok := value.(string); ok {
		return &s
	}
	return nil
}

func parsed(t *testing.T, text any) any {
	t.Helper()
	value, ok := codec.Parse([]byte(str(text)))
	if !ok {
		t.Fatalf("row input does not parse: %.200v", text)
	}
	return value
}

// recordBinding is the binding the rows were written for.
func recordBinding(t *testing.T) session.Binding {
	t.Helper()
	binding, ok := session.ReadBinding(section(t, rows(t, "tree"), "inputs")[0]["binding"])
	if !ok {
		t.Fatal("binding")
	}
	return binding
}

// decoders reads a value of each kind and spells what it read again.
var decoders = map[string]func(any, session.Binding) ([]byte, error){
	"session":     roundTripSession,
	"checkpoint":  roundTripCheckpoint,
	"source":      roundTripOriginal,
	"summary":     roundTripSummary,
	"attempt":     roundTripAttempt,
	"retirement":  roundTripRetirement,
	"admission":   roundTripAdmission,
	"lease":       roundTripLease,
	"completion":  roundTripCompletion,
	"publication": roundTripPublication,
}

func verdict(t *testing.T, name string, row map[string]any, data []byte, err error) {
	t.Helper()
	if code := str(row["code"]); code != "" || err != nil {
		if err == nil || err.Error() != code {
			t.Errorf("%s: %v want %q", name, err, code)
		}
		return
	}
	want := str(row["record"])
	if row["same"] == true {
		want = str(row["input"]) + "\n"
	}
	if string(data) != want {
		t.Errorf("%s:\n%s\nwant %s", name, data, want)
	}
}

func TestDecodingRows(t *testing.T) {
	binding := recordBinding(t)
	covered := map[string]bool{}
	for _, group := range section(t, rows(t, "record"), "decoded") {
		kind := str(group["kind"])
		decode := decoders[kind]
		if decode == nil {
			t.Fatalf("no decoder for %s", kind)
		}
		covered[kind] = true
		for _, row := range section(t, group, "cases") {
			data, err := decode(parsed(t, row["input"]), binding)
			input := str(row["input"])
			verdict(t, kind+" "+input[:min(len(input), 400)], row, data, err)
		}
	}
	if len(covered) != len(decoders) {
		t.Fatalf("rows cover %v", covered)
	}
}

func looseBinding(value any) session.Binding {
	f := members(value)
	return session.Binding{
		OwnerID:           str(f["ownerId"]),
		TaskID:            str(f["taskId"]),
		HostThreadID:      str(f["hostThreadId"]),
		SessionID:         str(f["sessionId"]),
		ProviderProfileID: str(f["providerProfileId"]),
		ModelID:           str(f["modelId"]),
		Mode:              str(f["mode"]),
	}
}

func number(value any) int64 {
	f, _ := value.(float64)
	return int64(f)
}

func looseContent(t *testing.T, value any) session.Content {
	t.Helper()
	f := members(value)
	out := codec.Object{}
	for _, member := range value.(codec.Object) {
		if member.Name == "goal" {
			member.Value = "placeholder"
		}
		out = append(out, member)
	}
	content, err := session.ValidateContent(out, contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	content.Goal = str(f["goal"])
	return content
}

// What each write of the TypeScript store puts on disk, or why it refuses.
func TestWritingRows(t *testing.T) {
	refused, written := 0, 0
	for i, row := range section(t, rows(t, "record"), "writes") {
		value := parsed(t, row["value"])
		input := str(row["value"])
		name := str(row["kind"]) + " " + string(session.Encode(float64(i))) + " " + input[:min(len(input), 300)]
		var data []byte
		var err error
		switch kind := str(row["kind"]); kind {
		case "session":
			// No session holds a value that the record schema refuses.
			held, ok := session.Read(value)
			if !ok {
				refused++
				if str(row["code"]) == "" {
					t.Errorf("%s: not read, and the row expects a record", name)
				}
				continue
			}
			written++
			data, err = EncodeSession(held)
		case "checkpoint":
			data, err = EncodeCheckpoint(looseEnvelope(t, value), contentBudget)
		case "retirement":
			data, err = EncodeRetirement(looseRetirement(value))
		default:
			t.Fatalf("no writer for %s", kind)
		}
		verdict(t, name, row, data, err)
	}
	if refused == 0 || written == 0 {
		t.Errorf("session rows: %d refused, %d written", refused, written)
	}
}

func TestFaultTellsALaterSchemaFromDamage(t *testing.T) {
	for text, want := range map[string]Code{
		`{"schemaVersion":2}`:    "X_UNSUPPORTED",
		`{"schemaVersion":"1"}`:  "X_UNSUPPORTED",
		`{"schemaVersion":null}`: "X_UNSUPPORTED",
		`{"schemaVersion":1}`:    "X_CORRUPT",
		`{}`:                     "X_CORRUPT",
		`[2]`:                    "X_CORRUPT",
		`"schemaVersion"`:        "X_CORRUPT",
		`null`:                   "X_CORRUPT",
	} {
		if got := fault(parsed(t, text), "X"); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
	if data, err := EncodeLease(Lease{}); err != nil || !strings.HasSuffix(string(data), "\n") {
		t.Error("a record ends its line")
	}
}

func roundTripAttempt(v any, b session.Binding) ([]byte, error) {
	a, err := DecodeAttempt(v, b)
	if err != nil {
		return nil, err
	}
	return retained.Attempt(a), nil
}

func roundTripRetirement(v any, b session.Binding) ([]byte, error) {
	r, err := DecodeRetirement(v, b)
	if err != nil {
		return nil, err
	}
	return EncodeRetirement(r)
}

func looseRetirement(value any) Retirement {
	f := members(value)
	return Retirement{
		OperationID:  str(f["operationId"]),
		Binding:      looseBinding(f["binding"]),
		Epoch:        number(f["epoch"]),
		SourceCursor: str(f["sourceCursor"]),
	}
}

func retirementValue(r Retirement) codec.Object {
	return codec.Object{
		{
			Name:  "schemaVersion",
			Value: 1.0,
		}, {
			Name:  "operationId",
			Value: r.OperationID,
		},
		{
			Name:  "binding",
			Value: r.Binding.Value(),
		}, {
			Name:  "epoch",
			Value: float64(r.Epoch),
		},
		{
			Name:  "sourceCursor",
			Value: r.SourceCursor,
		},
	}
}

// EncodeRetirement writes the record as the versions that stored it did.
func EncodeRetirement(retirement Retirement) ([]byte, error) {
	read, ok := readRetirement(retirementValue(retirement))
	if !ok {
		return nil, Code(retirementCode + "_INVALID")
	}
	return body(retirementCode, retirementKind, "retirement", retirementValue(read))
}

func roundTripSummary(v any, b session.Binding) ([]byte, error) {
	s, err := DecodeSummary(v, b, contentBudget)
	if err != nil {
		return nil, err
	}
	return retained.Summary(s), nil
}

func roundTripAdmission(v any, _ session.Binding) ([]byte, error) {
	a, err := DecodeAdmission(v)
	if err != nil {
		return nil, err
	}
	return EncodeAdmission(a)
}

func roundTripCheckpoint(v any, b session.Binding) ([]byte, error) {
	e, err := DecodeCheckpoint(v, b, contentBudget)
	if err != nil {
		return nil, err
	}
	return EncodeCheckpoint(e, contentBudget)
}

func looseEnvelope(t *testing.T, value any) session.Envelope {
	t.Helper()
	f := members(value)
	p := members(f["provider"])
	created, _ := f["createdAt"].(float64)
	return session.Envelope{
		SchemaVersion:       1,
		CheckpointID:        str(f["checkpointId"]),
		OperationID:         str(f["operationId"]),
		ProviderOperationID: str(f["providerOperationId"]),
		Binding:             looseBinding(f["binding"]),
		Epoch:               number(f["epoch"]),
		Source:              session.Source(str(f["source"])),
		SourceBoundary:      str(f["sourceBoundary"]),
		SourceCursor:        str(f["sourceCursor"]),
		ParentCheckpointID:  optional(f["parentCheckpointId"]),
		Provider: session.Provider{
			ProfileID: str(p["profileId"]),
			ModelID:   str(p["modelId"]),
			Mode:      str(p["mode"]),
		},
		CreatedAt: created,
		Content:   looseContent(t, f["content"]),
	}
}

func roundTripCompletion(v any, b session.Binding) ([]byte, error) {
	c, err := DecodeCompletion(v, b, "operation-1")
	if err != nil {
		return nil, err
	}
	return EncodeCompletion(c)
}

func roundTripLease(v any, _ session.Binding) ([]byte, error) {
	l, err := DecodeLease(v)
	if err != nil {
		return nil, err
	}
	return EncodeLease(l)
}
