package audit

import (
	"bytes"
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// written is each row as it is sent: the very bytes last holds where the row
// reads as it did.
func written(rows []audit.Entry, last held) [][]byte {
	out := make([][]byte, len(rows))
	// The row after the one found last is looked at first: most stand in order.
	next := 0
	var places map[string]int
	for n, row := range rows {
		at, found := next, next < len(last.rows) && last.rows[next].ID == row.ID
		if !found && len(last.rows) > 0 {
			if places == nil {
				places = make(map[string]int, len(last.rows))
				for place, was := range last.rows {
					places[was.ID] = place
				}
			}
			at, found = places[row.ID]
		}
		if !found {
			out[n] = audit.Marshal(row)
			continue
		}
		next = at + 1
		// Equal in every field and pointer: a segment served from memory.
		if last.rows[at] == row {
			out[n] = last.entries[at]
		} else if out[n] = audit.Marshal(row); bytes.Equal(out[n], last.entries[at]) {
			out[n] = last.entries[at]
		}
	}
	return out
}

// identical reports the very same bytes: an entry is never empty.
func identical(a, b []byte) bool { return &a[0] == &b[0] }

// alike reports that a reader of one read would be told nothing by the other.
func alike(a, b held) bool {
	return a.corrupt == b.corrupt && a.incomplete == b.incomplete && bytes.Equal(a.counters, b.counters) &&
		slices.EqualFunc(a.entries, b.entries, identical)
}

// lacking is the entries of read as a reader of base lacks them, nil where that
// is no shorter than the entries themselves.
func lacking(base, read held) [][]byte {
	places := make(map[*byte]int, len(base.entries))
	for place, entry := range base.entries {
		places[&entry[0]] = place
	}
	out := [][]byte{}
	from, count := 0, 0
	flush := func() {
		if count > 0 {
			out = append(out, []byte("["+strconv.Itoa(from)+","+strconv.Itoa(count)+"]"))
			count = 0
		}
	}
	for _, entry := range read.entries {
		place, stands := places[&entry[0]]
		switch {
		case !stands:
			flush()
			out = append(out, entry)
		case count > 0 && place == from+count:
			count++
		default:
			flush()
			from, count = place, 1
		}
	}
	flush()
	if len(out) >= len(read.entries) {
		return nil
	}
	return out
}
