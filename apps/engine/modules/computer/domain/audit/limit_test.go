package audit

import "testing"

func TestTheLimitsAreThoseOfTheExistingFiles(t *testing.T) {
	if Kept != (Limits{
		Days:         30,
		Bytes:        8388608,
		SegmentBytes: 65536,
		Entries:      20000,
	}) {
		t.Fatalf("%+v", Kept)
	}
	if Kept.Cutoff(31*86400000) != 86400000 {
		t.Fatal("cutoff")
	}
}
