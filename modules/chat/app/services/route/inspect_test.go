package route

import "testing"

func TestInspectNamesTheEpochACancelNeeds(t *testing.T) {
	w := newWorld(t)
	r := w.started("t", "a")
	got, err := w.service.Inspect(ctx, InspectQuery{"t"})
	if err != nil || *got != (InspectResult{Held: true, Epoch: r.epoch, Active: 1}) {
		t.Fatal(got, err)
	}
	w.answer(r)
	got, _ = w.service.Inspect(ctx, InspectQuery{"t"})
	if *got != (InspectResult{Epoch: r.epoch}) {
		t.Fatal(got)
	}
	if next := w.started("t", "b"); next.epoch != r.epoch+1 {
		t.Fatal(next.epoch)
	}
}
