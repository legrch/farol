package filesystem

import (
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// The request limit counts these encoded bytes, HTML escapes included: "<"
// costs six. Each frame is the request around its content.
func TestRequestSizeCountsEncodedBytes(t *testing.T) {
	size := func(op mutation.Operation) int {
		t.Helper()
		got, err := (Digester{}).RequestSize(clientport.MutationDigestInput{
			WorkspaceID: "work",
			Operation:   op,
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const frame = `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Content":"","ExpectedSHA256":null}}`
	room := 512*1024 - len(frame)
	content := strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
	if got := size(mutation.Write{
		RelativePath: "note.md",
		Content:      content,
	}); got != 512*1024 {
		t.Error("write", got)
	}
	hash := strings.Repeat("a", 64)
	editFrame := `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Edits":[{"OldText":"a","NewText":""}],"ExpectedSHA256":"` + hash + `"}}`
	room = 512*1024 - len(editFrame)
	content = strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
	edit := mutation.Edit{
		RelativePath:   "note.md",
		ExpectedSHA256: hash,
		Edits: []mutation.TextEdit{{
			OldText: "a",
			NewText: content,
		}},
	}
	if got := size(edit); got != 512*1024 {
		t.Error("edit", got)
	}
	// Every field has its own length, so a dropped or repeated one shows.
	for _, tc := range []struct {
		op   mutation.Operation
		want string
	}{
		{mutation.Write{
			RelativePath:   "p",
			Content:        "cc",
			ExpectedSHA256: &hash,
		}, `{"WorkspaceID":"work","Operation":{"RelativePath":"p","Content":"cc","ExpectedSHA256":"` + hash + `"}}`},
		{mutation.Edit{
			RelativePath:   "p",
			ExpectedSHA256: "hhh",
			Edits: []mutation.TextEdit{{
				OldText: "oooo",
				NewText: "nnnnn",
			}, {
				OldText: "a",
				NewText: "bb",
			}},
		}, `{"WorkspaceID":"work","Operation":{"RelativePath":"p","Edits":[{"OldText":"oooo","NewText":"nnnnn"},{"OldText":"a","NewText":"bb"}],"ExpectedSHA256":"hhh"}}`},
		{mutation.Remove{
			RelativePath:   "p",
			ExpectedSHA256: "hhh",
		}, `{"WorkspaceID":"work","Operation":{"RelativePath":"p","ExpectedSHA256":"hhh"}}`},
	} {
		if got := size(tc.op); got != len(tc.want) {
			t.Error(tc.op.Kind(), got, len(tc.want))
		}
	}
	if _, err := (Digester{}).RequestSize(clientport.MutationDigestInput{WorkspaceID: "work"}); err == nil {
		t.Error("measured no operation")
	}
}
