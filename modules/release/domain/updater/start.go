package updater

import "time"

const (
	psStart = "Mon Jan _2 15:04:05 2006"
	// Every zone is a whole number of quarter hours from UTC, at most fourteen
	// hours ahead and twelve behind.
	zoneStep, zoneAhead, zoneBehind = 15 * 60, 14 * 3600, 12 * 3600
)

// StartedAt reports whether token, a ps start time, is the wall clock of instant
// in some zone. A token is printed in the machine's zone at the time of reading,
// which a process that loaded its own zone earlier may not know.
func StartedAt(token string, instant time.Time) bool {
	local, err := time.ParseInLocation(psStart, token, time.UTC)
	if err != nil || local.Format(psStart) != token {
		return false
	}
	offset := local.Unix() - instant.Unix()
	return offset%zoneStep == 0 && offset <= zoneAhead && offset >= -zoneBehind
}

// SameStart reports whether two ps start readings name the process that wrote
// the run marker: recorded is the marker's own, writtenAt the instant the
// marker was written and current a reading taken now in zone.
//
// ps prints a start in the zone of the machine at the time of reading, so the
// same process reads differently once the owner changes zone. The writer's own
// instant is recovered: it wrote the marker within a quarter hour of starting,
// so one instant at or before writtenAt fits recorded in some zone. No process
// that took the PID later started at it. A marker written more than a quarter
// hour after the start (admission took longer than 900 s) recovers the wrong
// instant and is refused after a zone change.
func SameStart(recorded, writtenAt, current string, zone *time.Location) bool {
	if recorded == current {
		return true
	}
	local, localErr := time.ParseInLocation(psStart, recorded, time.UTC)
	written, writtenErr := time.ParseInLocation(time.RFC3339, writtenAt, time.UTC)
	if localErr != nil || writtenErr != nil {
		return false
	}
	since := (written.Unix() - local.Unix()) % zoneStep
	if since < 0 {
		since += zoneStep
	}
	started := written.Unix() - since
	if offset := local.Unix() - started; offset > zoneAhead || offset < -zoneBehind {
		return false
	}
	return time.Unix(started, 0).In(zone).Format(psStart) == current
}
