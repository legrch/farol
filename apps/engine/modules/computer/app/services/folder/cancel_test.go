package folder

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestAPreviewSendsOneEdit(t *testing.T) {
	w, s := opened(t, "write")
	w.offered = completed
	id := previewed(t, s)
	expect(t, apply(t, s, id).Outcome, connector.RecordDone, "")
	expect(t, apply(t, s, id).Outcome, connector.RecordRefused, rules.CodePreviewNotFound)
	if w.called("edit") != 1 || w.called("release") != 1 {
		t.Fatal(w.calls)
	}
}
