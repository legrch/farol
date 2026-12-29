package settings

import (
	"context"
	"testing"
	"time"
)

// A settled read is one behind every change: none under way before it or after it,
// and no write that was never read back.
func TestASettledReadWaitsForWhatIsUnderWay(t *testing.T) {
	for name, row := range map[string]struct {
		unread   bool
		changing []bool
		settled  bool
		looks    int
	}{
		"quiet":            {false, []bool{false, false}, true, 2},
		"a change before":  {false, []bool{true}, false, 1},
		"a change between": {false, []bool{false, true}, false, 2},
		"never read back":  {true, []bool{false}, false, 1},
	} {
		s, w := open(t, verified(t))
		if row.unread {
			w.on = map[string]func(){"saved": func() { w.loads = 1 << 20 }}
			change(t, s, ChangeCommand{Edit: narrow})
		}
		looks := 0
		s.deps.Changing = func() bool {
			looks++
			return looks <= len(row.changing) && row.changing[looks-1]
		}
		waiting, done := context.WithTimeout(t.Context(), 50*time.Millisecond)
		shown, err := s.Next(waiting, NextQuery{Settled: true})
		done()
		if err != nil || shown.Unsettled == row.settled || (shown.Document != nil) != row.settled || looks != row.looks {
			t.Errorf("%s: %+v %v, looked %d times", name, shown, err, looks)
		}
	}
}
