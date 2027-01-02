package browse

import (
	"strings"
	"testing"

	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestAListingAnswersExactBytes(t *testing.T) {
	full, empty, broken := listed(), listed(), listed()
	empty.Entries, empty.Truncated = nil, false
	broken.Root, broken.Entries = "/a\xffb", []string{"a\xffb"}
	for want, out := range map[string]browsesvc.ListFolderResult{
		`"root":{"path":"/disposable","device":"1","inode":"2"},"entries":["note.md","a \u0026 b/"],"truncated":true}`: full,
		`"root":{"path":"/disposable","device":"1","inode":"2"},"entries":[],"truncated":false}`:                       empty,
		// A message holds only valid text.
		`"root":{"path":"/a` + "\uFFFD" + `b","device":"1","inode":"2"},"entries":["a` + "\uFFFD" + `b"],"truncated":true}`: broken,
	} {
		owner := &folders{out: out}
		got, err := call(t.Context(), served(t, owner), "", asked)
		if err != nil || got == nil || got.Status != "ok" || string(got.Data) != `{`+receipt+`,"relativePath":".",`+want {
			t.Fatalf("%+v %v\n%s", got, err, got.Data)
		}
		if len(owner.asked) != 1 || owner.asked[0] != (browsesvc.ListFolderCommand{
			WorkspaceID:  "work",
			RelativePath: ".",
			Publication: identity.Publication{
				Fence:              "1",
				StoreRevision:      "4",
				SettingsRevision:   "8",
				Generation:         "3",
				ApprovalDigest:     strings.Repeat("a", 64),
				PublishOperationID: "publication",
			},
		}) {
			t.Fatal("asked", owner.asked)
		}
	}
}
