package lease

import (
	"strings"
	"testing"
)

func TestParent(t *testing.T) {
	name := "download-" + strings.Repeat("ab", 16)
	for given, want := range map[string]bool{
		name: true, name + ".removing": true, name + ".removing.x": false, name + "a": false, "download-short": false, "x" + name: false,
	} {
		if Parent(given) != want {
			t.Errorf("%s: %t", given, !want)
		}
	}
}

func TestReport(t *testing.T) {
	for name, row := range map[string]struct {
		report               Report
		complete, incomplete bool
	}{
		"nothing there": {Report{}, true, false},
		"no root":       {Report{Absent: true, Unscanned: []string{"/root"}}, false, false},
		"one kept":      {Report{Kept: []Kept{{"/root/x", LiveOwner}}}, false, false},
		"one not read":  {Report{Unscanned: []string{"/root"}}, false, true},
		"one failure":   {Report{Faults: []Fault{{"/root", "EIO"}}}, false, true},
	} {
		if row.report.Complete() != row.complete || row.report.Incomplete() != row.incomplete {
			t.Errorf("%s: complete %t, incomplete %t", name, row.report.Complete(), row.report.Incomplete())
		}
	}
	var r Report
	r.Skip("/a")
	r.Skip("/a")
	if len(r.Unscanned) != 1 {
		t.Fatal(r.Unscanned)
	}
}
