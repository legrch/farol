package lease

import (
	"testing"
	"time"
)

func TestInstant(t *testing.T) {
	lisbon, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		text string
		zone *time.Location
		want time.Time
	}{
		{"Fri Nov 20 10:00:00 2026", time.UTC, time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)},
		{"Wed Jul  1 10:00:00 2026", lisbon, time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)},
		{"Sun Oct 25 03:00:00 2026", lisbon, time.Date(2026, 10, 25, 3, 0, 0, 0, time.UTC)},
	} {
		if got, ok := Instant(row.text, row.zone); !ok || got != row.want.UnixMilli() {
			t.Errorf("%s in %s = %d %t", row.text, row.zone, got, ok)
		}
	}
	for text, why := range map[string]string{
		"Sun Oct 25 01:30:00 2026": "the hour that is repeated",
		"Sun Mar 29 01:30:00 2026": "the hour that is skipped",
		"25 Oct 2026":              "no start",
		"":                         "nothing",
	} {
		if got, ok := Instant(text, lisbon); ok {
			t.Errorf("%s is the instant %d", why, got)
		}
	}
}
