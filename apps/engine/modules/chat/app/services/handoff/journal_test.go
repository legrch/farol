package handoff

import (
	"context"
	"errors"
	"testing"
)

func TestOpenJournalSelectsOneWayForTheStart(t *testing.T) {
	lost := errors.New("opening refused")
	for name, c := range map[string]struct {
		fresh           bool
		lifetime        string
		strict, handoff int
	}{
		"handoff":       {lifetime: "host-1", handoff: 1},
		"fresh":         {fresh: true, lifetime: "host-1", strict: 1},
		"fresh-unnamed": {fresh: true, strict: 1},
		"legacy":        {strict: 1},
	} {
		for _, fail := range []error{nil, lost} {
			strict, handoff := 0, 0
			err := OpenJournal(context.Background(), c.fresh, c.lifetime,
				func(context.Context) error { strict++; return fail },
				func(context.Context) error { handoff++; return fail })
			if err != fail || strict != c.strict || handoff != c.handoff {
				t.Fatal(name, fail, err, strict, handoff)
			}
		}
	}
}
