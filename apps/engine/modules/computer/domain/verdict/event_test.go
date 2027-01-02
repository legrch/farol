package verdict

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

func TestAnEventStatesAnswersOrThrows(t *testing.T) {
	for event, want := range map[string]struct {
		verdict Verdict
		coded   bool
		ok      bool
	}{
		`{"stated":{"outcome":"done","code":null}}`: {
			verdict: Verdict{Done, ""},
			ok:      true,
		},
		`{"thrown":true}`: {
			verdict: Verdict{Unknown, "OPERATION_SYNC_THROW"},
			coded:   true,
			ok:      true,
		},
		`{"answered":{"value":{"ok":true}}}`: {
			verdict: Verdict{Done, ""},
			ok:      true,
		},
		`{}`:                            {},
		`{"thrown":true,"answered":{}}`: {},
		`{"stated":{"outcome":"done"}}`: {},
	} {
		in, _ := fields.Members([]byte(event))
		got, coded, ok := Ended("general.update", in)
		if got != want.verdict || coded != want.coded || ok != want.ok {
			t.Error(event, got, coded, ok)
		}
	}
}
