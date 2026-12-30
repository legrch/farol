package source

import "testing"

func TestTimestampAdmitsOnlyItsOwnSpelling(t *testing.T) {
	for _, s := range []string{"1970-01-01T00:00:00.000Z", "+010000-02-29T00:00:00.000Z", "-000001-01-01T00:00:00.000Z"} {
		if ms, ok := timestamp(s); !ok || iso(ms) != s {
			t.Fatal(s, ms, ok)
		}
	}
	for _, s := range []string{"2026-02-30T00:00:00.000Z", "2026-10-04T09:00:00Z", "+002026-10-04T09:00:00.000Z"} {
		if _, ok := timestamp(s); ok {
			t.Fatal("accepted", s)
		}
	}
}
