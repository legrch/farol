package ledger

import "testing"

func TestRetire(t *testing.T) {
	for _, test := range []struct {
		name string
		list []Entry
		want bool
	}{
		{"empty", nil, false},
		{"settled", []Entry{{Phase: Settled}, {Phase: Settled}}, false},
		{"pending", []Entry{{Phase: Settled}, {Phase: Pending}}, true},
		{"unsettled", []Entry{{Phase: Unsettled}}, true},
		{"missing", []Entry{{Missing: true}}, true},
	} {
		if got := Retire(entries(test.list...)); got != test.want {
			t.Fatal(test.name, got)
		}
	}
}
