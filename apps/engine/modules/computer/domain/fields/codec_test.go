package fields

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
		o, ok := Members([]byte(raw))
		if got := ok && o.Closed([]string{"id"}, "label"); got != want {
			t.Errorf("%s: closed = %v", raw, got)
		}
	}
}
