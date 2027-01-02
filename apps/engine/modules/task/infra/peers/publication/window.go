package publication

import "time"

// window is where a selection that lives stopWindow begins. A selection lives 12
// hours at most, so the window moves on before it ends, and stays put meanwhile:
// the clients of a lifetime are of one equal selection. Its owner locks it.
type window struct {
	from time.Time
}

func (w *window) start(now time.Time) time.Time {
	if w.from.IsZero() || now.Before(w.from) || !now.Before(w.from.Add(stopWindow-stopMargin)) {
		w.from = now
	}
	return w.from
}
