package handoff

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// These direct owning checks are mutation-sensitive: removing the origin or ACK
// requirement alone makes its corresponding regression fail.
func TestClosedRecordRequiresOriginAndACK(t *testing.T) {
	_, m, _ := prepared(t)
	r := handoff.CopyRecord(*m.head.Record)
	r.Stage = handoff.Acknowledged
	r.ACK = &handoff.ACK{Publication: r.Publication}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	t.Run("origin", func(t *testing.T) {
		bad := handoff.CopyRecord(r)
		bad.Origin = ""
		if err := bad.Validate(); err == nil {
			t.Fatal("missing origin accepted")
		}
	})
	t.Run("ACK", func(t *testing.T) {
		bad := handoff.CopyRecord(r)
		bad.ACK = nil
		if err := bad.Validate(); err == nil {
			t.Fatal("missing initiating host ACK accepted")
		}
	})
}
