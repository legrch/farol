package publication

import (
	"testing"
	"time"
)

func TestAWindowStaysPutAndMovesOnBeforeItEnds(t *testing.T) {
	var w window
	began := time.Unix(1000, 0)
	for name, c := range map[string]struct {
		now  time.Time
		want time.Time
	}{
		"the first":          {began, began},
		"meanwhile":          {began.Add(stopWindow - stopMargin - time.Second), began},
		"before it ends":     {began.Add(stopWindow - stopMargin), began.Add(stopWindow - stopMargin)},
		"a clock moved back": {began.Add(-time.Hour), began.Add(-time.Hour)},
	} {
		w = window{}
		w.start(began)
		if got := w.start(c.now); !got.Equal(c.want) {
			t.Error(name, got)
		}
	}
}
