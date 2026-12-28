package session

import (
	"math"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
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
	"session": func(v any, b session.Binding) ([]byte, error) {
		s, err := DecodeSession(v, b)
		if err != nil {
			return nil, err
		}
		return EncodeSession(s)
	},
	"checkpoint": func(v any, b session.Binding) ([]byte, error) {
		e, err := DecodeCheckpoint(v, b, contentBudget)
		if err != nil {
			return nil, err
		}
		return EncodeCheckpoint(e, contentBudget)
	},
	"source": func(v any, b session.Binding) ([]byte, error) {
		o, err := DecodeOriginal(v, b)
		if err != nil {
			return nil, err
		}
		return EncodeOriginal(o)
	},
	"summary": func(v any, b session.Binding) ([]byte, error) {
		s, err := DecodeSummary(v, b, contentBudget)
		if err != nil {
			return nil, err
		}
		return EncodeSummary(s, contentBudget)
	},
	"attempt": func(v any, b session.Binding) ([]byte, error) {
		a, err := DecodeAttempt(v, b)
		if err != nil {
			return nil, err
		}
		return EncodeAttempt(a)
	},
	"retirement": func(v any, b session.Binding) ([]byte, error) {
		r, err := DecodeRetirement(v, b)
		if err != nil {
			return nil, err
		}
		return EncodeRetirement(r)
	},
	"admission": func(v any, _ session.Binding) ([]byte, error) {
		a, err := DecodeAdmission(v)
		if err != nil {
			return nil, err
		}
		return EncodeAdmission(a)
	},
	"lease": func(v any, _ session.Binding) ([]byte, error) {
		l, err := DecodeLease(v)
		if err != nil {
			return nil, err
		}
		return EncodeLease(l)
	},
	"completion": func(v any, b session.Binding) ([]byte, error) {
		c, err := DecodeCompletion(v, b, "operation-1")
		if err != nil {
			return nil, err
		}
		return EncodeCompletion(c)
	},
	"publication": func(v any, b session.Binding) ([]byte, error) {
		p, sum, err := DecodePublication(v, b, contentBudget)
		if err != nil {
			return nil, err
		}
		data, again, err := EncodePublication(p, contentBudget)
		if again != sum {
			return nil, Code("digest changed")
		}
		return data, err
	},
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

func TestTaskBindingRows(t *testing.T) {
	for i, row := range section(t, rows(t, "record"), "tasks") {
		entry := DecodeTaskBinding(parsed(t, row["value"]), str(row["session"]))
		want := codec.Object{{Name: "readable", Value: entry.Readable}, {Name: "key", Value: entry.Key}}
		if entry.Readable {
			want[1] = codec.Member{Name: "binding", Value: entry.Binding.Value()}
		}
		if got := string(session.Encode(want)); got != str(row["entry"]) {
			t.Errorf("%d: %s want %s", i, got, row["entry"])
		}
	}
}

// ---- values as TypeScript holds them, before any schema ----------------------

func looseBinding(value any) session.Binding {
	f := members(value)
	return session.Binding{
		OwnerID: str(f["ownerId"]), TaskID: str(f["taskId"]), HostThreadID: str(f["hostThreadId"]),
		SessionID: str(f["sessionId"]), ProviderProfileID: str(f["providerProfileId"]),
		ModelID: str(f["modelId"]), Mode: str(f["mode"]),
	}
}

func number(value any) int64 {
	f, _ := value.(float64)
	return int64(f)
}

func looseSession(value any) session.Session {
	f := members(value)
	o := members(f["operation"])
	return session.Session{
		Binding: looseBinding(f["binding"]), Epoch: number(f["epoch"]), Phase: session.Phase(str(f["phase"])),
		Operation: &session.Operation{
			Request:     session.Request{OperationID: str(o["operationId"]), Source: session.Source(str(o["source"])), SourceBoundary: str(o["sourceBoundary"])},
			SourceEpoch: number(o["sourceEpoch"]), SummaryDispatch: session.Dispatch(str(o["summaryDispatch"])),
		},
		BlockedCode: optional(f["blockedCode"]),
	}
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

func looseEnvelope(t *testing.T, value any) session.Envelope {
	t.Helper()
	f := members(value)
	p := members(f["provider"])
	created, _ := f["createdAt"].(float64)
	return session.Envelope{
		SchemaVersion: 1, CheckpointID: str(f["checkpointId"]), OperationID: str(f["operationId"]),
		ProviderOperationID: str(f["providerOperationId"]), Binding: looseBinding(f["binding"]),
		Epoch: number(f["epoch"]), Source: session.Source(str(f["source"])),
		SourceBoundary: str(f["sourceBoundary"]), SourceCursor: str(f["sourceCursor"]),
		ParentCheckpointID: optional(f["parentCheckpointId"]),
		Provider:           session.Provider{ProfileID: str(p["profileId"]), ModelID: str(p["modelId"]), Mode: str(p["mode"])},
		CreatedAt:          created, Content: looseContent(t, f["content"]),
	}
}

func looseOriginal(value any) session.Original {
	f := members(value)
	history, _ := f["history"].([]any)
	return session.Original{
		OperationID: str(f["operationId"]), Binding: looseBinding(f["binding"]),
		Source: session.Source(str(f["source"])), SourceBoundary: str(f["sourceBoundary"]),
		Variant: session.Variant(str(f["variant"])), History: history,
	}
}

func looseSummary(t *testing.T, value any) Summary {
	t.Helper()
	f := members(value)
	return Summary{
		OperationID: str(f["operationId"]), Binding: looseBinding(f["binding"]),
		ProviderOperationID: str(f["providerOperationId"]), SourceCursor: str(f["sourceCursor"]),
		Content: looseContent(t, f["content"]),
	}
}

func looseAttempt(value any) Attempt {
	f := members(value)
	return Attempt{
		OperationID: str(f["operationId"]), Binding: looseBinding(f["binding"]),
		Source: session.Source(str(f["source"])), SourceBoundary: str(f["sourceBoundary"]),
		Phase: Progress(str(f["phase"])), ConversationURL: optional(f["conversationUrl"]),
		TurnUserID: optional(f["turnUserId"]), TurnAssistantID: optional(f["turnAssistantId"]),
	}
}

func looseRetirement(value any) Retirement {
	f := members(value)
	return Retirement{OperationID: str(f["operationId"]), Binding: looseBinding(f["binding"]), Epoch: number(f["epoch"]), SourceCursor: str(f["sourceCursor"])}
}

// What each write of the TypeScript store puts on disk, or why it refuses.
func TestWritingRows(t *testing.T) {
	for i, row := range section(t, rows(t, "record"), "writes") {
		value := parsed(t, row["value"])
		var data []byte
		var err error
		switch kind := str(row["kind"]); kind {
		case "session":
			data, err = EncodeSession(looseSession(value))
		case "checkpoint":
			data, err = EncodeCheckpoint(looseEnvelope(t, value), contentBudget)
		case "source":
			data, err = EncodeOriginal(looseOriginal(value))
		case "summary":
			data, err = EncodeSummary(looseSummary(t, value), contentBudget)
		case "attempt":
			data, err = EncodeAttempt(looseAttempt(value))
		case "retirement":
			data, err = EncodeRetirement(looseRetirement(value))
		default:
			t.Fatalf("no writer for %s", kind)
		}
		input := str(row["value"])
		verdict(t, str(row["kind"])+" "+string(session.Encode(float64(i)))+" "+input[:min(len(input), 300)], row, data, err)
	}
}

func TestCheckPublicationRefusesAShapeItCannotRead(t *testing.T) {
	for _, value := range []any{nil, codec.Object{}, codec.Object{{Name: "checkpoint", Value: nil}, {Name: "expected", Value: nil}}} {
		if _, err := CheckPublication(value, contentBudget); err != publicationInvalid {
			t.Errorf("%s: %v", session.Encode(value), err)
		}
	}
	if _, _, err := EncodePublication(Publication{}, contentBudget); err != publicationInvalid {
		t.Errorf("empty: %v", err)
	}
	if _, err := EncodeCheckpoint(session.Envelope{}, contentBudget); err != session.EnvelopeInvalid {
		t.Errorf("checkpoint: %v", err)
	}
}

func TestFaultTellsALaterSchemaFromDamage(t *testing.T) {
	for text, want := range map[string]Code{
		`{"schemaVersion":2}`: "X_UNSUPPORTED", `{"schemaVersion":"1"}`: "X_UNSUPPORTED", `{"schemaVersion":null}`: "X_UNSUPPORTED",
		`{"schemaVersion":1}`: "X_CORRUPT", `{}`: "X_CORRUPT", `[2]`: "X_CORRUPT", `"schemaVersion"`: "X_CORRUPT", `null`: "X_CORRUPT",
	} {
		if got := fault(parsed(t, text), "X"); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
	if data, err := EncodeLease(Lease{}); err != nil || !strings.HasSuffix(string(data), "\n") {
		t.Error("a record ends its line")
	}
}

// deep is a history whose own record is depth values deep: the record, its
// member and the history array are three of them.
func deep(depth int) []any {
	var value any = []any{}
	for range depth - 4 {
		value = []any{value}
	}
	return []any{value}
}

func deepOriginal(t *testing.T, history []any) session.Original {
	t.Helper()
	original := looseOriginal(parsed(t, section(t, rows(t, "tree"), "inputs")[0]["source"]))
	original.History = history
	return original
}

// The writer never makes a record its own reader refuses: one bound, on the
// whole record with its wrappers.
func TestARecordNestsNoDeeperThanItIsRead(t *testing.T) {
	const bound = 10000
	at := deepOriginal(t, deep(bound))
	data, err := EncodeOriginal(at)
	if err != nil {
		t.Fatal(err)
	}
	value, ok := codec.Parse(data)
	if !ok {
		t.Fatal("a record at the bound does not read")
	}
	if _, err := DecodeOriginal(value, at.Binding); err != nil {
		t.Fatal(err)
	}
	if data, err := EncodeOriginal(deepOriginal(t, deep(bound+1))); err == nil || err.Error() != "CONTEXT_SOURCE_INVALID" || data != nil {
		t.Errorf("past the bound: %v", err)
	}
	// A publication wraps the same history in two more values.
	publication := func(history []any) Publication {
		p, _, err := DecodePublication(parsed(t, publicationRow(t)), recordBinding(t), contentBudget)
		if err != nil {
			t.Fatal(err)
		}
		p.Expected.Source.History = history
		p.Expected.SourceSHA256 = Digest(originalValue(p.Expected.Source))
		return p
	}
	data, _, err = EncodePublication(publication(deep(bound-2)), contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := codec.Parse(data); !ok {
		t.Fatal("a publication at the bound does not read")
	}
	if data, _, err := EncodePublication(publication(deep(bound-1)), contentBudget); err != publicationInvalid || data != nil {
		t.Errorf("publication past the bound: %v", err)
	}
}

func publicationRow(t *testing.T) string {
	t.Helper()
	for _, e := range section(t, rows(t, "tree"), "entries") {
		if strings.Contains(str(e["path"]), "/publication-") {
			return str(e["text"])
		}
	}
	t.Fatal("no publication in the tree")
	return ""
}

// Nothing outside the ordered JSON representation is written or digested: it
// would be spelled as null, or read back as another value.
func TestOnlyTheOrderedRepresentationIsWritten(t *testing.T) {
	cycle := []any{nil}
	cycle[0] = cycle
	text := "s"
	valid := decodedPublication(t)
	for name, value := range map[string]any{
		"int": 1, "int64": int64(1), "pointer": &text, "nil pointer": (*string)(nil), "map": map[string]any{},
		"not a number": math.NaN(), "infinity": math.Inf(1), "strings": []string{"a"},
		"bytes that are not text": "\xff", "a pair held in halves": "\xed\xa0\xbd\xed\xb8\x80",
		"a repeated name":      codec.Object{{Name: "a", Value: 1.0}, {Name: "a", Value: 2.0}},
		"a name out of order":  codec.Object{{Name: "b", Value: 1.0}, {Name: "1", Value: 2.0}},
		"a name that is bytes": codec.Object{{Name: "\xff", Value: 1.0}},
		"a cycle":              cycle,
	} {
		history := []any{codec.Object{{Name: "nested", Value: []any{value}}}}
		if data, err := EncodeOriginal(deepOriginal(t, history)); data != nil || err == nil || err.Error() != "CONTEXT_SOURCE_INVALID" {
			t.Errorf("source %s: %s %v", name, data, err)
		}
		request := valid
		request.Expected.Source.History = history
		if name != "a cycle" {
			request.Expected.SourceSHA256 = Digest(originalValue(request.Expected.Source))
		}
		if data, sum, err := EncodePublication(request, contentBudget); data != nil || sum != "" || err != publicationInvalid {
			t.Errorf("publication %s: %v", name, err)
		}
		if _, err := CheckPublication(request.Value(), contentBudget); err != publicationInvalid {
			t.Errorf("check %s: %v", name, err)
		}
	}
	legitimate := []any{nil, "\xed\xa0\x80", codec.Object{{Name: "1", Value: nil}, {Name: "a", Value: false}}, []any(nil)}
	data, err := EncodeOriginal(deepOriginal(t, legitimate))
	if err != nil || !strings.Contains(string(data), `"history":[null,"\ud800",{"1":null,"a":false},[]]`) {
		t.Errorf("legitimate: %s %v", data, err)
	}
}

// decodedPublication is the publication of the tree TypeScript wrote.
func decodedPublication(t *testing.T) Publication {
	t.Helper()
	p, _, err := DecodePublication(parsed(t, publicationRow(t)), recordBinding(t), contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A decoded record shares nothing with the value it was decoded from.
func TestDecodedRecordsOwnTheirHistory(t *testing.T) {
	binding := recordBinding(t)
	history := func() []any {
		return []any{codec.Object{{Name: "role", Value: "user"}, {Name: "parts", Value: []any{"one"}}}}
	}
	change := func(list []any) {
		list[0].(codec.Object)[1].Value.([]any)[0] = "changed"
		list[0].(codec.Object)[0].Value = "changed"
	}
	const stored = `[{"role":"user","parts":["one"]}]`

	original := deepOriginal(t, history())
	data, err := EncodeOriginal(original)
	if err != nil {
		t.Fatal(err)
	}
	input := parsed(t, string(data))
	decoded, err := DecodeOriginal(input, binding)
	if err != nil {
		t.Fatal(err)
	}
	change(members(members(input)["source"])["history"].([]any))
	if got := string(session.Encode(decoded.History)); got != stored {
		t.Errorf("the input reaches the source: %s", got)
	}
	input = parsed(t, string(data))
	decoded, _ = DecodeOriginal(input, binding)
	change(decoded.History)
	if got := string(session.Encode(members(members(input)["source"])["history"])); got != stored {
		t.Errorf("the source reaches the input: %s", got)
	}

	request := decodedPublication(t)
	request.Expected.Source.History = history()
	request.Expected.SourceSHA256 = Digest(originalValue(request.Expected.Source))
	value := request.Value()
	checked, err := CheckPublication(value, contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	record, sum, err := EncodePublication(request, contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	wire := parsed(t, string(record))
	read, _, err := DecodePublication(wire, binding, contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	change(request.Expected.Source.History)
	change(members(members(members(members(wire)["request"])["expected"])["source"])["history"].([]any))
	for name, p := range map[string]Publication{"checked": checked, "decoded": read} {
		if got := Digest(p.Value()); got != sum {
			t.Errorf("%s publication changed with its input", name)
		}
	}
}
