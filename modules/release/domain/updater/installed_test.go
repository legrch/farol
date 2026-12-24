package updater

import (
	"testing"

	release "github.com/legrch/farol/modules/release/domain"
)

func TestUntouchedNamesTheInstalledBuildOfTheAction(t *testing.T) {
	source, target := release.HelperBuild{BuildID: "old"}, release.HelperBuild{BuildID: "new"}
	request := release.HelperRequest{Source: source, Target: target}
	for _, c := range []struct {
		action string
		want   release.HelperBuild
		known  bool
	}{
		{"apply", source, true},
		{"rollback", target, true},
		{"recover", release.HelperBuild{}, false},
		{"", release.HelperBuild{}, false},
	} {
		request.Action = c.action
		if got, ok := Untouched(request); got != c.want || ok != c.known {
			t.Fatalf("%q: %v %v", c.action, got, ok)
		}
	}
}
