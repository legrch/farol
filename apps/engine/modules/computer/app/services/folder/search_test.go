package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Folders are bound by path: a reboot that renumbered the volume, or a folder
// recreated at the same path, is read as before.
func TestASearchIsBoundByPathAndNotByTheSavedPair(t *testing.T) {
	ctx := context.Background()
	for _, now := range []authority.RootIdentity{{Device: "9", Inode: "2"}, {Device: "1", Inode: "3"}} {
		w, s := opened(t, "ready")
		w.disk["/farol-folders/a"] = now
		found := must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: folderA, RelativePath: ".", Pattern: "x"}))
		expect(t, found.Outcome, connector.RecordDone, "")
	}
}
