package conversation

import "testing"

func TestCanonical(t *testing.T) {
	rows := policyRows(t).Addresses
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	for _, row := range rows {
		if got := Canonical(row.URL, text(row.Origin)); got != row.Canonical {
			t.Errorf("Canonical(%q, %q) = %v", row.URL, text(row.Origin), got)
		}
	}
}

func TestCanonicalLoopbackOrigin(t *testing.T) {
	for origin, want := range map[string]string{
		"http://127.0.0.1:4173/page": "http://127.0.0.1:4173",
		"HTTP://127.0.0.1:04173":     "http://127.0.0.1:4173",
		"http://127.0.0.1:80":        "http://127.0.0.1",
		"http://127.0.0.1":           "http://127.0.0.1",
		"http://127.0.0.1:65536":     "",
		"http://:secret@127.0.0.1":   "",
		"http://127.0.0.2":           "",
		"https://127.0.0.1":          "",
		"%":                          "",
		"":                           "",
	} {
		if got := loopbackOrigin(origin); got != want {
			t.Errorf("loopbackOrigin(%q) = %q, want %q", origin, got, want)
		}
	}
}
