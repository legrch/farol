package filesystem

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestMutationDigestJSONStringifyUnicodeControlsAndOrderedEdits(t *testing.T) {
	cases := []struct {
		op   mutation.Operation
		want string
	}{
		{mutation.Write{RelativePath: "note.md", Content: "<>&😀\u2028\u2029\b\f\n\r\t\x01\"\\"}, "65f967f9b20d3bca47e75ff5ed9da48e6d44ccb685c26ef3de9376b187b5046c"},
		{mutation.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64), Edits: []mutation.TextEdit{{OldText: "a", NewText: "b"}, {OldText: "c", NewText: "d"}}}, "38da363f85bf46f1e30e222c4ac408fc9adfd33ba26ca95591ba3aaa03421033"},
	}
	for _, c := range cases {
		got, err := (Digester{}).Digest(client.MutationDigestInput{WorkspaceID: "work", Operation: c.op})
		if err != nil || got != c.want {
			t.Fatalf("got %s %v; want %s", got, err, c.want)
		}
	}
	op := mutation.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64), Edits: []mutation.TextEdit{{OldText: "c", NewText: "d"}, {OldText: "a", NewText: "b"}}}
	got, err := (Digester{}).Digest(client.MutationDigestInput{WorkspaceID: "work", Operation: op})
	if err != nil || got == cases[1].want {
		t.Fatal("lost edit order")
	}
}

func TestScratchDigestBindsOriginalDirectoryIdentity(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	binding := mutation.ScratchBinding{RunID: id, Root: "/work", Leaf: mutation.ScratchPath(id),
		RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "42"}, ExpectedInventory: mutation.EmptyScratchInventory}
	digest := func(workspace string, b mutation.ScratchBinding) string {
		t.Helper()
		got, err := (Digester{}).Digest(client.MutationDigestInput{WorkspaceID: workspace, Operation: mutation.Scratch{Binding: b}})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	baseline := digest("work", binding)
	want := payloadHash([]byte(`["work","workspace.self-test-scratch",".farol-self-test-00000000-0000-4000-8000-000000000001","00000000-0000-4000-8000-000000000001","/work","7","42","empty"]`))
	if baseline != want {
		t.Fatalf("scratch fingerprint %s, want %s", baseline, want)
	}
	changes := []mutation.ScratchBinding{binding, binding, binding, binding}
	changes[0].Root = "/other"
	changes[1].RootIdentity.Device = "8"
	changes[2].RootIdentity.Inode = "43"
	changes[3].RunID = "00000000-0000-4000-8000-000000000002"
	changes[3].Leaf = mutation.ScratchPath(changes[3].RunID)
	for _, changed := range changes {
		if digest("work", changed) == baseline {
			t.Fatalf("scratch fingerprint ignored a changed binding: %#v", changed)
		}
	}
	if digest("other", binding) == baseline {
		t.Fatal("scratch fingerprint ignored workspace")
	}
}

func TestRemoveDigestBindsWorkspacePathAndPreimage(t *testing.T) {
	op := mutation.Remove{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64)}
	digest := func(workspace string, op mutation.Remove) string {
		t.Helper()
		got, err := (Digester{}).Digest(client.MutationDigestInput{WorkspaceID: workspace, Operation: op})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := payloadHash([]byte(`["work","workspace.remove","note.md","` + strings.Repeat("a", 64) + `"]`))
	if got := digest("work", op); got != want {
		t.Fatalf("wrong remove digest: %s", got)
	}
	changed := op
	changed.ExpectedSHA256 = strings.Repeat("b", 64)
	if digest("work", changed) == want || digest("other", op) == want {
		t.Fatal("remove digest ignored preimage or workspace")
	}
	changed = op
	changed.RelativePath = "other.md"
	if digest("work", changed) == want {
		t.Fatal("remove digest ignored path")
	}
}

// The bytes of the request the limit counts, for every operation.
func TestRequestGoldenBytes(t *testing.T) {
	sha, empty := "digest", ""
	for _, tc := range []struct {
		name      string
		operation mutation.Operation
		want      string
	}{
		{"WriteNew", mutation.Write{RelativePath: "a<b>&c\u2028ж.md", Content: "<&>\n"}, `{"WorkspaceID":"work","Operation":{"RelativePath":"a\u003cb\u003e\u0026c\u2028ж.md","Content":"\u003c\u0026\u003e\n","ExpectedSHA256":null}}`},
		{"WriteExpected", mutation.Write{RelativePath: "note.md", ExpectedSHA256: &sha}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Content":"","ExpectedSHA256":"digest"}}`},
		{"WriteEmptyExpected", mutation.Write{RelativePath: "note.md", ExpectedSHA256: &empty}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Content":"","ExpectedSHA256":""}}`},
		{"Edit", mutation.Edit{RelativePath: "note.md", Edits: []mutation.TextEdit{{OldText: "<", NewText: "&"}}, ExpectedSHA256: sha}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Edits":[{"OldText":"\u003c","NewText":"\u0026"}],"ExpectedSHA256":"digest"}}`},
		{"EditNil", mutation.Edit{}, `{"WorkspaceID":"work","Operation":{"RelativePath":"","Edits":null,"ExpectedSHA256":""}}`},
		{"EditEmpty", mutation.Edit{Edits: []mutation.TextEdit{}}, `{"WorkspaceID":"work","Operation":{"RelativePath":"","Edits":[],"ExpectedSHA256":""}}`},
		{"Remove", mutation.Remove{RelativePath: "note.md", ExpectedSHA256: sha}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","ExpectedSHA256":"digest"}}`},
		{"RemoveEmpty", mutation.Remove{}, `{"WorkspaceID":"work","Operation":{"RelativePath":"","ExpectedSHA256":""}}`},
	} {
		got, err := requestBytes(client.MutationDigestInput{WorkspaceID: "work", Operation: tc.operation})
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
	}
}

// The request limit counts these encoded bytes, HTML escapes included: "<"
// costs six. Each frame is the request around its content.
func TestRequestSizeCountsEncodedBytes(t *testing.T) {
	size := func(op mutation.Operation) int {
		t.Helper()
		got, err := (Digester{}).RequestSize(client.MutationDigestInput{WorkspaceID: "work", Operation: op})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const frame = `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Content":"","ExpectedSHA256":null}}`
	room := 512*1024 - len(frame)
	content := strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
	if got := size(mutation.Write{RelativePath: "note.md", Content: content}); got != 512*1024 {
		t.Error("write", got)
	}
	hash := strings.Repeat("a", 64)
	editFrame := `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Edits":[{"OldText":"a","NewText":""}],"ExpectedSHA256":"` + hash + `"}}`
	room = 512*1024 - len(editFrame)
	content = strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
	edit := mutation.Edit{RelativePath: "note.md", ExpectedSHA256: hash, Edits: []mutation.TextEdit{{OldText: "a", NewText: content}}}
	if got := size(edit); got != 512*1024 {
		t.Error("edit", got)
	}
	// Every field has its own length, so a dropped or repeated one shows.
	for _, tc := range []struct {
		op   mutation.Operation
		want string
	}{
		{mutation.Write{RelativePath: "p", Content: "cc", ExpectedSHA256: &hash}, `{"WorkspaceID":"work","Operation":{"RelativePath":"p","Content":"cc","ExpectedSHA256":"` + hash + `"}}`},
		{mutation.Edit{RelativePath: "p", ExpectedSHA256: "hhh", Edits: []mutation.TextEdit{{OldText: "oooo", NewText: "nnnnn"}, {OldText: "a", NewText: "bb"}}}, `{"WorkspaceID":"work","Operation":{"RelativePath":"p","Edits":[{"OldText":"oooo","NewText":"nnnnn"},{"OldText":"a","NewText":"bb"}],"ExpectedSHA256":"hhh"}}`},
		{mutation.Remove{RelativePath: "p", ExpectedSHA256: "hhh"}, `{"WorkspaceID":"work","Operation":{"RelativePath":"p","ExpectedSHA256":"hhh"}}`},
	} {
		if got := size(tc.op); got != len(tc.want) {
			t.Error(tc.op.Kind(), got, len(tc.want))
		}
	}
	if _, err := (Digester{}).RequestSize(client.MutationDigestInput{WorkspaceID: "work"}); err == nil {
		t.Error("measured no operation")
	}
}
