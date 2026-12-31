package folder

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestAnEditIsBoundByPathAndNotByTheSavedPair(t *testing.T) {
	for _, now := range []authority.RootIdentity{{Device: "9", Inode: "2"}, {Device: "1", Inode: "3"}} {
		w, s := opened(t, "write")
		w.offered = completed
		w.disk["/farol-folders/a"] = now
		expect(t, apply(t, s, previewed(t, s)).Outcome, connector.RecordDone, "")
		if w.called("edit") != 1 {
			t.Fatal(w.calls)
		}
	}
}
