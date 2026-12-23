package operation

import "testing"

func TestHistoryRoom(t *testing.T) {
	records := func(total, open int) []Record {
		all := make([]Record, total)
		for i := range all {
			all[i].Phase = Acknowledged
			if i < open {
				all[i].Phase = Retained
			}
		}
		return all
	}
	// What the bytes may be while 257 records of the largest size still fit.
	const edge = 32<<20 - 257*(64<<10)
	for name, c := range map[string]struct {
		history History
		want    bool
	}{
		"empty":                   {History{}, true},
		"the last record":         {History{Records: records(16383, 0)}, true},
		"full of records":         {History{Records: records(16384, 0)}, false},
		"the last open attempt":   {History{Records: records(300, 255)}, true},
		"full of open attempts":   {History{Records: records(300, 256)}, false},
		"the last byte":           {History{Bytes: edge}, true},
		"no room for the growth":  {History{Bytes: edge + 1}, false},
		"a prepared one is open":  {History{Records: append(records(255, 255), Record{Phase: Prepared})}, false},
		"an intended one is open": {History{Records: append(records(255, 255), Record{Phase: Intended})}, false},
		"an acknowledged one not": {History{Records: append(records(255, 255), Record{Phase: Acknowledged})}, true},
	} {
		if got := c.history.Room(); got != c.want {
			t.Error(name, got)
		}
	}
}
