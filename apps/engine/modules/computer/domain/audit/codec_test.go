package audit

import "testing"

func TestClosedObjectDistinguishesNullFromAMissingField(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"id":null}`:              true,
		`{"id":null,"label":"ok"}`: true,
		`{}`:                       false,
		`{"label":null}`:           false,
		`{"id":null,"other":true}`: false,
		`null`:                     false,
	} {
		o, ok := members([]byte(raw))
		if got := ok && o.closed([]string{"id"}, "label"); got != want {
			t.Errorf("%s: closed = %v", raw, got)
		}
	}
}
