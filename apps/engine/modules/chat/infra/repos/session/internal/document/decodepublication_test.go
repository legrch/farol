package document

import (
	"math"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func roundTripPublication(v any, b session.Binding) ([]byte, error) {
	p, sum, err := DecodePublication(v, b, contentBudget)
	if err != nil {
		return nil, err
	}
	data, again, err := publicationLine(p)
	if again != sum {
		return nil, Code("digest changed")
	}
	return data, err
}

// publicationLine is the record of a publication intent as an earlier engine
// stored it, and the digest of its request.
func publicationLine(p Publication) ([]byte, string, error) {
	value := p.Value()
	sum := Digest(value)
	data, err := line(PublicationCode, publicationKind,
		codec.Member{
			Name:  "request",
			Value: value,
		},
		codec.Member{
			Name:  "requestSHA256",
			Value: sum,
		})
	return data, sum, err
}

func publicationRecord(t *testing.T, p Publication) ([]byte, string) {
	t.Helper()
	data, sum, err := publicationLine(p)
	if err != nil {
		t.Fatal(err)
	}
	return data, sum
}

func TestAPublicationShapeItCannotReadIsRefused(t *testing.T) {
	for _, value := range []any{nil, codec.Object{}, codec.Object{{
		Name:  "checkpoint",
		Value: nil,
	}, {
		Name:  "expected",
		Value: nil,
	}}} {
		if _, ok := readPublication(value); ok {
			t.Errorf("%s accepted", session.Encode(value))
		}
	}
	if _, ok := readPublication(Publication{}.Value()); ok {
		t.Error("empty accepted")
	}
	if _, err := EncodeCheckpoint(session.Envelope{}, contentBudget); err != domain.ErrCheckpointEnvelopeInvalid {
		t.Errorf("checkpoint: %v", err)
	}
}

func publicationRow(t *testing.T) string {
	t.Helper()
	for _, e := range retained.Section(t, retained.Rows(t, "tree"), "entries") {
		if strings.Contains(retained.Text(e["path"]), "/publication-") {
			return retained.Text(e["text"])
		}
	}
	t.Fatal("no publication in the tree")
	return ""
}

// Nothing outside the ordered JSON representation is read as a request: it
// would be spelled as null, or read back as another value.
func TestOnlyTheOrderedRepresentationIsRead(t *testing.T) {
	cycle := []any{nil}
	cycle[0] = cycle
	text := "s"
	valid := decodedPublication(t)
	for name, value := range map[string]any{
		"int":                     1,
		"int64":                   int64(1),
		"pointer":                 &text,
		"nil pointer":             (*string)(nil),
		"map":                     map[string]any{},
		"not a number":            math.NaN(),
		"infinity":                math.Inf(1),
		"strings":                 []string{"a"},
		"bytes that are not text": "\xff",
		"a pair held in halves":   "\xed\xa0\xbd\xed\xb8\x80",
		"a repeated name": codec.Object{{
			Name:  "a",
			Value: 1.0,
		}, {
			Name:  "a",
			Value: 2.0,
		}},
		"a name out of order": codec.Object{{
			Name:  "b",
			Value: 1.0,
		}, {
			Name:  "1",
			Value: 2.0,
		}},
		"a name that is bytes": codec.Object{{
			Name:  "\xff",
			Value: 1.0,
		}},
		"a cycle": cycle,
	} {
		history := []any{codec.Object{{
			Name:  "nested",
			Value: []any{value},
		}}}
		request := valid
		request.Expected.Source.History = history
		if name != "a cycle" {
			request.Expected.SourceSHA256 = Digest(originalValue(request.Expected.Source))
		}
		if _, ok := readPublication(request.Value()); ok {
			t.Errorf("%s accepted", name)
		}
	}
	legitimate := []any{nil, "\xed\xa0\x80", codec.Object{{
		Name:  "1",
		Value: nil,
	}, {
		Name:  "a",
		Value: false,
	}}, []any(nil)}
	request := valid
	request.Expected.Source.History = legitimate
	request.Expected.SourceSHA256 = Digest(originalValue(request.Expected.Source))
	if _, ok := readPublication(request.Value()); !ok {
		t.Error("legitimate refused")
	}
	data, _, err := publicationLine(request)
	if err != nil || !strings.Contains(string(data), `"history":[null,"\ud800",{"1":null,"a":false},[]]`) {
		t.Errorf("legitimate: %s %v", data, err)
	}
}

// decodedPublication is the publication of the tree TypeScript wrote.
func decodedPublication(t *testing.T) Publication {
	t.Helper()
	p, _, err := DecodePublication(retained.Parsed(t, publicationRow(t)), retained.RecordBinding(t), contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A decoded record shares nothing with the value it was decoded from.
func TestDecodedRecordsOwnTheirHistory(t *testing.T) {
	binding := retained.RecordBinding(t)
	history := func() []any {
		return []any{codec.Object{{
			Name:  "role",
			Value: "user",
		}, {
			Name:  "parts",
			Value: []any{"one"},
		}}}
	}
	change := func(list []any) {
		list[0].(codec.Object)[1].Value.([]any)[0] = "changed"
		list[0].(codec.Object)[0].Value = "changed"
	}
	const stored = `[{"role":"user","parts":["one"]}]`

	original := deepOriginal(t, history())
	data := retained.Original(original)
	input := retained.Parsed(t, string(data))
	decoded, err := DecodeOriginal(input, binding)
	if err != nil {
		t.Fatal(err)
	}
	change(retained.Members(retained.Members(input)["source"])["history"].([]any))
	if got := string(session.Encode(decoded.History)); got != stored {
		t.Errorf("the input reaches the source: %s", got)
	}
	input = retained.Parsed(t, string(data))
	decoded, _ = DecodeOriginal(input, binding)
	change(decoded.History)
	if got := string(session.Encode(retained.Members(retained.Members(input)["source"])["history"])); got != stored {
		t.Errorf("the source reaches the input: %s", got)
	}

	request := decodedPublication(t)
	request.Expected.Source.History = history()
	request.Expected.SourceSHA256 = Digest(originalValue(request.Expected.Source))
	value := request.Value()
	shaped, ok := readPublication(value)
	if !ok {
		t.Fatal("request does not read")
	}
	checked, err := shaped.check(contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	record, sum := publicationRecord(t, request)
	wire := retained.Parsed(t, string(record))
	read, _, err := DecodePublication(wire, binding, contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	change(request.Expected.Source.History)
	change(retained.Members(retained.Members(retained.Members(retained.Members(wire)["request"])["expected"])["source"])["history"].([]any))
	for name, p := range map[string]Publication{
		"checked": checked,
		"decoded": read,
	} {
		if got := Digest(p.Value()); got != sum {
			t.Errorf("%s publication changed with its input", name)
		}
	}
}
