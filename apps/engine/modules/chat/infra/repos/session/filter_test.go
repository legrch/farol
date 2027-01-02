package session

import (
	"strings"
	"testing"
)

func TestFilterNames(t *testing.T) {
	key := strings.Repeat("0a", 32)
	for name, want := range map[string][3]bool{
		key + ".json":                  {true, false, true},
		"publication-" + key + ".json": {false, true, false},
		"12.json":                      {false, false, true},
		".json":                        {},
		"a.json":                       {},
		key:                            {},
		strings.ToUpper(key) + ".json": {},
		"." + key + ".json.tmp-00":     {},
		key[1:] + ".json":              {},
	} {
		got := [3]bool{keyed(name), prefixed(name, "publication-"), operationRecord(name)}
		if got != want {
			t.Errorf("%q: %v", name, got)
		}
	}
	if epochName(12) != "12.json" {
		t.Error(epochName(12))
	}
}
