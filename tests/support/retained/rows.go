package retained

// The rows were recorded from the TypeScript store the Go one replaced, and are
// frozen: an old profile holds what they hold. They hold lone surrogates, so
// the domain's Parse reads them.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// ContentBudget bounds the checkpoint content of the rows.
const ContentBudget = 256 * 1024

// Rows reads the fixture of the rows named name.
func Rows(t testing.TB, name string) map[string]any {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// A test runs in its package: the fixtures lie under the module's root.
	for root != filepath.Dir(root) {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		root = filepath.Dir(root)
	}
	data, err := os.ReadFile(filepath.Join(root, "tests", "fixtures", "context-"+name+"-rows.json"))
	if err != nil {
		t.Fatal(err)
	}
	value, ok := codec.Parse(data)
	if !ok {
		t.Fatalf("%s rows do not parse", name)
	}
	return Members(value)
}

// Members are the members of an object by name.
func Members(value any) map[string]any {
	out := map[string]any{}
	object, _ := value.(codec.Object)
	for _, member := range object {
		out[member.Name] = member.Value
	}
	return out
}

// Section is the list of rows a document holds under name, which is never empty.
func Section(t testing.TB, document map[string]any, name string) []map[string]any {
	t.Helper()
	list, _ := document[name].([]any)
	if len(list) == 0 {
		t.Fatalf("no %s rows", name)
	}
	out := make([]map[string]any, len(list))
	for i, row := range list {
		out[i] = Members(row)
	}
	return out
}

// Text is a string of a row, or empty.
func Text(value any) string {
	s, _ := value.(string)
	return s
}

// Optional is a string of a row, or nil.
func Optional(value any) *string {
	if s, ok := value.(string); ok {
		return &s
	}
	return nil
}

func number(value any) int64 {
	f, _ := value.(float64)
	return int64(f)
}

// Parsed is the value a row states as text.
func Parsed(t testing.TB, text any) any {
	t.Helper()
	value, ok := codec.Parse([]byte(Text(text)))
	if !ok {
		t.Fatalf("row input does not parse: %.200v", text)
	}
	return value
}

// RecordBinding is the binding the rows were written for.
func RecordBinding(t testing.TB) session.Binding {
	t.Helper()
	binding, ok := session.ReadBinding(Section(t, Rows(t, "tree"), "inputs")[0]["binding"])
	if !ok {
		t.Fatal("binding")
	}
	return binding
}

// LooseBinding takes a binding from a row without judging it.
func LooseBinding(value any) session.Binding {
	f := Members(value)
	return session.Binding{
		OwnerID:           Text(f["ownerId"]),
		TaskID:            Text(f["taskId"]),
		HostThreadID:      Text(f["hostThreadId"]),
		SessionID:         Text(f["sessionId"]),
		ProviderProfileID: Text(f["providerProfileId"]),
		ModelID:           Text(f["modelId"]),
		Mode:              Text(f["mode"]),
	}
}

// LooseContent takes content from a row, keeping its goal as written.
func LooseContent(t testing.TB, value any) session.Content {
	t.Helper()
	f := Members(value)
	out := codec.Object{}
	for _, member := range value.(codec.Object) {
		if member.Name == "goal" {
			member.Value = "placeholder"
		}
		out = append(out, member)
	}
	content, err := session.ValidateContent(out, ContentBudget)
	if err != nil {
		t.Fatal(err)
	}
	content.Goal = Text(f["goal"])
	return content
}

// LooseOriginal takes the history of a source from a row without judging it.
func LooseOriginal(value any) session.Original {
	f := Members(value)
	history, _ := f["history"].([]any)
	return session.Original{
		OperationID:    Text(f["operationId"]),
		Binding:        LooseBinding(f["binding"]),
		Source:         session.Source(Text(f["source"])),
		SourceBoundary: Text(f["sourceBoundary"]),
		Variant:        session.Variant(Text(f["variant"])),
		History:        history,
	}
}

// LooseRetirement takes a retirement from a row without judging it.
func LooseRetirement(value any) session.Retirement {
	f := Members(value)
	return session.Retirement{
		OperationID:  Text(f["operationId"]),
		Binding:      LooseBinding(f["binding"]),
		Epoch:        number(f["epoch"]),
		SourceCursor: Text(f["sourceCursor"]),
	}
}
