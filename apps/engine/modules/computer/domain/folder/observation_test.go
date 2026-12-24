package folder

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestDriftIsNamed(t *testing.T) {
	bound := &authority.RootIdentity{Device: "1", Inode: "2"}
	for name, one := range map[string]struct {
		bound, measured *authority.RootIdentity
		want            Drift
	}{
		"same":       {bound, &authority.RootIdentity{Device: "1", Inode: "2"}, Same},
		"renumbered": {bound, &authority.RootIdentity{Device: "9", Inode: "2"}, Renumbered},
		"replaced":   {bound, &authority.RootIdentity{Device: "1", Inode: "3"}, Different},
		"gone":       {bound, nil, Unmeasured},
		"unbound":    {nil, bound, Unmeasured},
	} {
		if got := Classify(one.bound, one.measured); got != one.want {
			t.Error(name, got)
		}
	}
}
