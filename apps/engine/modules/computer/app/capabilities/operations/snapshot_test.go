package operations

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestASnapshotIsThatOfTheLog(t *testing.T) {
	s, _, _ := composed(t)
	l, _ := lasting(s)
	if _, _, err := l.Append(t.Context(), writer, []audit.Item{{Event: event()}}, nil); err != nil {
		t.Fatal(err)
	}
	if page, err := l.Snapshot(t.Context(), writer, "", ""); err != nil || len(page.Entries) != 1 {
		t.Fatal(page, err)
	}
}
