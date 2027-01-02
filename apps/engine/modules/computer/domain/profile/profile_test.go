package profile

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestComputer(t *testing.T) {
	for name, c := range map[string]struct {
		claimed  string
		recorded string
		saved    string
		want     string
		err      error
	}{
		"nothing names one":                   {},
		"only claimed":                        {claimed: "a"},
		"recorded":                            {recorded: "a", want: "a"},
		"saved":                               {saved: "a", want: "a"},
		"recorded and saved agree":            {recorded: "a", saved: "a", want: "a"},
		"claimed and recorded agree":          {claimed: "a", recorded: "a", want: "a"},
		"claimed and saved agree":             {claimed: "a", saved: "a", want: "a"},
		"recorded and saved differ":           {recorded: "a", saved: "b", err: domain.ErrProfileComputer},
		"claimed and recorded differ":         {claimed: "a", recorded: "b", err: domain.ErrProfileComputer},
		"claimed and saved differ":            {claimed: "a", saved: "b", err: domain.ErrProfileComputer},
		"claim agrees with the recorded only": {claimed: "a", recorded: "a", saved: "b", err: domain.ErrProfileComputer},
	} {
		if got, err := Computer(c.claimed, c.recorded, c.saved); got != c.want || err != c.err {
			t.Error(name, got, err)
		}
	}
}
