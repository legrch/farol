package document

import "testing"

func TestConnectorAcceptsTheEmptyRecordAndRefusesAnotherProfile(t *testing.T) {
	other := New(
		Pair{"generation", 1.0}, Pair{"profile", "other"}, Pair{"tunnelId", nil}, Pair{"tunnelClient", nil},
		Pair{"credential", "missing"}, Pair{"runtime", nil}, Pair{"confirmed", nil},
	)
	for _, tc := range []struct {
		name  string
		value any
		want  bool
	}{
		{"empty record", emptyConnector(), true},
		{"another profile", other, false},
		{"not a record", nil, false},
	} {
		if _, _, ok := connector(tc.value, true); ok != tc.want {
			t.Errorf("%s: ok = %v, want %v", tc.name, ok, tc.want)
		}
	}
}
