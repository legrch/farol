package ledger

import "testing"

func TestRetire(t *testing.T) {
	for _, test := range []struct {
		name string
		busy bool
		list []Entry
		want bool
	}{
		{"empty", false, nil, false},
		{"busy", true, nil, true},
		{"settled", false, []Entry{{Phase: Settled}, {Phase: Settled}}, false},
		{"pending", false, []Entry{{Phase: Settled}, {Phase: Pending}}, true},
		{"unsettled", false, []Entry{{Phase: Unsettled}}, true},
		{"missing", false, []Entry{{Missing: true}}, true},
	} {
		if got := Retire(test.busy, entries(test.list...)); got != test.want {
			t.Fatal(test.name, got)
		}
	}
}
