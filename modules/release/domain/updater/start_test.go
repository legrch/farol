package updater

import (
	"testing"
	"time"
)

// ps prints a start time in the zone of the machine at the time of reading, so
// after the owner changes zone the same process reads differently.
func TestSameStartSurvivesAZoneChange(t *testing.T) {
	const written = "2026-12-20T11:42:07.512Z"
	const recorded = "Sun Dec 20 14:42:06 2026" // written at UTC+3
	west := time.FixedZone("", -4*3600)
	odd := time.FixedZone("", 5*3600+45*60)
	for _, c := range []struct {
		name, recorded, written, current string
		zone                             *time.Location
		want                             bool
	}{
		{"same zone", recorded, written, recorded, west, true},
		{"moved west", recorded, written, "Sun Dec 20 07:42:06 2026", west, true},
		{"moved to a quarter-hour zone", recorded, written, "Sun Dec 20 17:27:06 2026", odd, true},
		{"one second later", recorded, written, "Sun Dec 20 07:42:07 2026", west, false},
		{"a later process", recorded, written, "Sun Dec 20 09:00:00 2026", west, false},
		{"written too late to tell", recorded, "2026-12-20T12:42:07.512Z", "Sun Dec 20 07:42:06 2026", west, false},
		{"no zone is that far", "Mon Dec 21 14:42:06 2026", written, "Sun Dec 20 07:42:06 2026", west, false},
		{"unreadable recorded", "birth", written, "Sun Dec 20 07:42:06 2026", west, false},
		{"unreadable write instant", recorded, "later", "Sun Dec 20 07:42:06 2026", west, false},
		{"unreadable current", recorded, written, "", west, false},
	} {
		if got := SameStart(c.recorded, c.written, c.current, c.zone); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestStartedAtReadsTheInstantInAnyZone(t *testing.T) {
	// Sun Dec 20 11:42:06 2026 UTC, with a fraction ps does not print.
	born := time.Date(2026, 12, 20, 11, 42, 6, 500_000_000, time.UTC)
	for _, token := range []string{
		"Sun Dec 20 11:42:06 2026", "Sun Dec 20 14:42:06 2026", "Sun Dec 20 07:42:06 2026",
		"Sun Dec 20 17:27:06 2026", "Mon Dec 21 01:42:06 2026",
	} {
		if !StartedAt(token, born) {
			t.Error("refused", token)
		}
	}
	for _, token := range []string{
		"Sun Dec 20 11:42:07 2026", "Sun Dec 20 12:00:00 2026", "Mon Dec 21 01:57:06 2026",
		"Sat Dec 19 23:27:06 2026", "Mon Dec 20 11:42:06 2026", "birth", "",
	} {
		if StartedAt(token, born) {
			t.Error("accepted", token)
		}
	}
}
