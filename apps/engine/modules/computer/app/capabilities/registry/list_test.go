package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestListIsTheRecordedOne(t *testing.T) {
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	want := document.Compact(read(t, golden+"tools-list/all.json"))
	if got := r.open(t).List(); string(got) != string(want) {
		t.Errorf("got %s", got)
	}
}
