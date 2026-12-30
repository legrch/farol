package process

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestListRefusesStaleSlotBeforeLookup(t *testing.T) {
	r := route(t)
	r.fails = authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	const name = "computer.process.list"
	out, err := r.call(t, t.Context(), name, "", encoded(t, bodies()[name]))
	if err != nil || out.Code != "AUTHORITY_EXPIRED" || r.checked != 1 || r.built != 0 {
		t.Fatal(out, err)
	}
}
