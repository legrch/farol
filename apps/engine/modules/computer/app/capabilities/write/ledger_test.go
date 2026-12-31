package write

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

func TestOnlyTheOwnLedgerIsComposed(t *testing.T) {
	writer := Writer{}
	c := New(Dependencies{Writer: func() Writer { return writer }})
	for _, tc := range []struct{ records, joined bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		writer = Writer{Joined: tc.joined}
		if tc.records {
			writer.Records = unreadRecords{}
		}
		want := repo.ConnectorLedger(nil)
		if tc.records && tc.joined {
			want = unreadRecords{}
		}
		if c.Ledger() != want {
			t.Fatal(tc, c.Ledger())
		}
	}
}
