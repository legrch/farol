package document

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

const contentBudget = retained.ContentBudget

var (
	binding = session.Binding{
		OwnerID:           "owner-1",
		TaskID:            "task-1",
		HostThreadID:      "thread-1",
		SessionID:         "session-1",
		ProviderProfileID: "profile-1",
		ModelID:           "model-1",
		Mode:              "standard",
	}
	asked = session.Request{
		OperationID:    "operation-1",
		Source:         session.RetainedAgent,
		SourceBoundary: "boundary-1",
	}
)

func otherBinding(task string) session.Binding {
	other := binding
	other.TaskID, other.SessionID = task, "session-"+task
	return other
}

func must[T any](value T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func content(goal string) session.Content {
	return session.Content{
		Goal:         goal,
		NextSafeStep: "continue",
	}
}

// loose is a checkpoint of b as one compaction made it.
func loose(t *testing.T, b session.Binding, id string, at float64) session.Envelope {
	t.Helper()
	requested := must(retained.Begun(session.New(b), session.Request{
		OperationID:    "operation-" + id,
		Source:         session.RetainedAgent,
		SourceBoundary: "message-" + id,
	}).RequestCheckpoint())(t)
	out := must(session.NewEnvelope(requested, content("goal of "+id), session.Metadata{
		CheckpointID:        id,
		ProviderOperationID: "provider-" + id,
		ParentCheckpointID:  requested.LastCheckpointID(),
		SourceCursor:        "cursor-" + id,
		CreatedAt:           at,
	}))(t)
	return must(session.ValidateEnvelope(out.Value(), contentBudget))(t)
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
	if code := retained.Text(row["code"]); code != "" || err != nil {
		if err == nil || err.Error() != code {
			t.Errorf("%s: %v want %q", name, err, code)
		}
		return
	}
	want := retained.Text(row["record"])
	if row["same"] == true {
		want = retained.Text(row["input"]) + "\n"
	}
	if string(data) != want {
		t.Errorf("%s:\n%s\nwant %s", name, data, want)
	}
}

func TestDecodingRows(t *testing.T) {
	binding := retained.RecordBinding(t)
	covered := map[string]bool{}
	for _, group := range retained.Section(t, retained.Rows(t, "record"), "decoded") {
		kind := retained.Text(group["kind"])
		decode := decoders[kind]
		if decode == nil {
			t.Fatalf("no decoder for %s", kind)
		}
		covered[kind] = true
		for _, row := range retained.Section(t, group, "cases") {
			data, err := decode(retained.Parsed(t, row["input"]), binding)
			input := retained.Text(row["input"])
			verdict(t, kind+" "+input[:min(len(input), 400)], row, data, err)
		}
	}
	if len(covered) != len(decoders) {
		t.Fatalf("rows cover %v", covered)
	}
}

func number(value any) int64 {
	f, _ := value.(float64)
	return int64(f)
}

// What each write of the TypeScript store puts on disk, or why it refuses.
func TestWritingRows(t *testing.T) {
	refused, written := 0, 0
	for i, row := range retained.Section(t, retained.Rows(t, "record"), "writes") {
		value := retained.Parsed(t, row["value"])
		input := retained.Text(row["value"])
		name := retained.Text(row["kind"]) + " " + string(session.Encode(float64(i))) + " " + input[:min(len(input), 300)]
		var data []byte
		var err error
		switch kind := retained.Text(row["kind"]); kind {
		case "session":
			// No session holds a value that the record schema refuses.
			held, ok := session.Read(value)
			if !ok {
				refused++
				if retained.Text(row["code"]) == "" {
					t.Errorf("%s: not read, and the row expects a record", name)
				}
				continue
			}
			written++
			data, err = EncodeSession(held)
		case "checkpoint":
			data, err = EncodeCheckpoint(looseEnvelope(t, value), contentBudget)
		case "retirement":
			data, err = EncodeRetirement(retained.LooseRetirement(value))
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
		if got := fault(retained.Parsed(t, text), "X"); got != want {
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

func retirementValue(r session.Retirement) codec.Object {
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
func EncodeRetirement(retirement session.Retirement) ([]byte, error) {
	read, ok := readRetirement(retirementValue(retirement))
	if !ok {
		return nil, Code(RetirementCode + "_INVALID")
	}
	return body(RetirementCode, retirementKind, "retirement", retirementValue(read))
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
	f := retained.Members(value)
	p := retained.Members(f["provider"])
	created, _ := f["createdAt"].(float64)
	return session.Envelope{
		SchemaVersion:       1,
		CheckpointID:        retained.Text(f["checkpointId"]),
		OperationID:         retained.Text(f["operationId"]),
		ProviderOperationID: retained.Text(f["providerOperationId"]),
		Binding:             retained.LooseBinding(f["binding"]),
		Epoch:               number(f["epoch"]),
		Source:              session.Source(retained.Text(f["source"])),
		SourceBoundary:      retained.Text(f["sourceBoundary"]),
		SourceCursor:        retained.Text(f["sourceCursor"]),
		ParentCheckpointID:  retained.Optional(f["parentCheckpointId"]),
		Provider: session.Provider{
			ProfileID: retained.Text(p["profileId"]),
			ModelID:   retained.Text(p["modelId"]),
			Mode:      retained.Text(p["mode"]),
		},
		CreatedAt: created,
		Content:   retained.LooseContent(t, f["content"]),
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
