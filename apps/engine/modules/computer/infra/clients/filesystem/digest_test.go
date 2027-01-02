package filesystem

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestMutationDigestJSONStringifyUnicodeControlsAndOrderedEdits(t *testing.T) {
	cases := []struct {
		op   mutation.Operation
		want string
	}{
		{mutation.Write{
			RelativePath: "note.md",
			Content:      "<>&😀\u2028\u2029\b\f\n\r\t\x01\"\\",
		}, "65f967f9b20d3bca47e75ff5ed9da48e6d44ccb685c26ef3de9376b187b5046c"},
		{mutation.Edit{
			RelativePath:   "note.md",
			ExpectedSHA256: strings.Repeat("a", 64),
			Edits: []mutation.TextEdit{{
				OldText: "a",
				NewText: "b",
			}, {
				OldText: "c",
				NewText: "d",
			}},
		}, "38da363f85bf46f1e30e222c4ac408fc9adfd33ba26ca95591ba3aaa03421033"},
	}
	for _, c := range cases {
		got, err := (Digester{}).Digest(clientport.MutationDigestInput{
			WorkspaceID: "work",
			Operation:   c.op,
		})
		if err != nil || got != c.want {
			t.Fatalf("got %s %v; want %s", got, err, c.want)
		}
	}
	op := mutation.Edit{
		RelativePath:   "note.md",
		ExpectedSHA256: strings.Repeat("a", 64),
		Edits: []mutation.TextEdit{{
			OldText: "c",
			NewText: "d",
		}, {
			OldText: "a",
			NewText: "b",
		}},
	}
	got, err := (Digester{}).Digest(clientport.MutationDigestInput{
		WorkspaceID: "work",
		Operation:   op,
	})
	if err != nil || got == cases[1].want {
		t.Fatal("lost edit order")
	}
}

func TestRemoveDigestBindsWorkspacePathAndPreimage(t *testing.T) {
	op := mutation.Remove{
		RelativePath:   "note.md",
		ExpectedSHA256: strings.Repeat("a", 64),
	}
	removed := func(workspace string, op mutation.Remove) string {
		t.Helper()
		got, err := (Digester{}).Digest(clientport.MutationDigestInput{
			WorkspaceID: workspace,
			Operation:   op,
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := digest.Of([]byte(`["work","workspace.remove","note.md","` + strings.Repeat("a", 64) + `"]`))
	if got := removed("work", op); got != want {
		t.Fatalf("wrong remove digest: %s", got)
	}
	changed := op
	changed.ExpectedSHA256 = strings.Repeat("b", 64)
	if removed("work", changed) == want || removed("other", op) == want {
		t.Fatal("remove digest ignored preimage or workspace")
	}
	changed = op
	changed.RelativePath = "other.md"
	if removed("work", changed) == want {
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
		{"WriteNew", mutation.Write{
			RelativePath: "a<b>&c\u2028ж.md",
			Content:      "<&>\n",
		}, `{"WorkspaceID":"work","Operation":{"RelativePath":"a\u003cb\u003e\u0026c\u2028ж.md","Content":"\u003c\u0026\u003e\n","ExpectedSHA256":null}}`},
		{"WriteExpected", mutation.Write{
			RelativePath:   "note.md",
			ExpectedSHA256: &sha,
		}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Content":"","ExpectedSHA256":"digest"}}`},
		{"WriteEmptyExpected", mutation.Write{
			RelativePath:   "note.md",
			ExpectedSHA256: &empty,
		}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Content":"","ExpectedSHA256":""}}`},
		{"Edit", mutation.Edit{
			RelativePath: "note.md",
			Edits: []mutation.TextEdit{{
				OldText: "<",
				NewText: "&",
			}},
			ExpectedSHA256: sha,
		}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Edits":[{"OldText":"\u003c","NewText":"\u0026"}],"ExpectedSHA256":"digest"}}`},
		{"EditNil", mutation.Edit{}, `{"WorkspaceID":"work","Operation":{"RelativePath":"","Edits":null,"ExpectedSHA256":""}}`},
		{"EditEmpty", mutation.Edit{Edits: []mutation.TextEdit{}}, `{"WorkspaceID":"work","Operation":{"RelativePath":"","Edits":[],"ExpectedSHA256":""}}`},
		{"Remove", mutation.Remove{
			RelativePath:   "note.md",
			ExpectedSHA256: sha,
		}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","ExpectedSHA256":"digest"}}`},
		{"RemoveEmpty", mutation.Remove{}, `{"WorkspaceID":"work","Operation":{"RelativePath":"","ExpectedSHA256":""}}`},
	} {
		got, err := requestBytes(clientport.MutationDigestInput{
			WorkspaceID: "work",
			Operation:   tc.operation,
		})
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
	}
}
