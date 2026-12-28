package audit

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/envelope"
)

func TestOnlyTheHostAsksForTheNoticeOfAnInterruptedCommand(t *testing.T) {
	store := &memory{}
	log := openedWith(t, composed(store))
	for n, want := range []string{`{"recorded":true}`, `{"recorded":false}`} {
		if status, code, got := call(t, log.Host(), "operation.log.interrupted", `{}`); status != "ok" || text(got) != want {
			t.Fatal(n, status, code, got)
		}
	}
	if len(store.entries) != 1 || !audit.Noticed(store.entries) {
		t.Fatal(store.entries)
	}
	if _, told := log.Socket(envelope.Method{})["operation.log.interrupted"]; told {
		t.Fatal("an attached process may write the notice")
	}
}
