package selection

import (
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

type foreignSelection struct {
	clientport.ProfileSelection
}

func TestProfileSelectionKeepsTheExactSealedPair(t *testing.T) {
	s := testSelection()
	sealed := ProfileSelection{Selection: s}
	if sealed.Binding() != s.Binding || sealed.Followup != (FollowupQualification{}) || SelectedProfile(sealed) != sealed {
		t.Fatal(sealed)
	}
	sealed.Followup = authorityFollowup(s)
	if sealed.Followup == (FollowupQualification{}) || SelectedProfile(sealed) != sealed {
		t.Fatal(sealed)
	}
	if SelectedProfile(foreignSelection{sealed}) != (ProfileSelection{}) {
		t.Fatal("foreign selection was adopted")
	}
}
