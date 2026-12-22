package update

import (
	"slices"
	"testing"
)

func TestEachEffectAcceptsItsOwnAnswersOnly(t *testing.T) {
	answers := map[string]Answer{
		"done": Done{}, "refused": Refused{}, "expired": Expired{}, "restored": Restored{}, "found": Found{},
		"staged": Staged{}, "handoff": Handoff{}, "notice": Notice{}, "preference": Preference{},
	}
	for kind, want := range map[EffectKind][]string{
		Publish:             {"done"},
		RecoverRetained:     {"refused", "restored"},
		Discover:            {"found", "refused"},
		Transfer:            {"refused", "staged"},
		Import:              {"refused", "staged"},
		Retain:              {"done", "refused"},
		SkipBuild:           {"done", "refused"},
		DeferBuild:          {"done", "refused"},
		Apply:               {"handoff"},
		ApplyQuitting:       {"handoff"},
		RestorePrevious:     {"handoff"},
		DescribeNotice:      {"expired", "notice"},
		MarkSeen:            {"done", "expired", "refused"},
		ResolveFailure:      {"done", "expired", "refused"},
		ReadAutomatic:       {"preference"},
		WriteAutomatic:      {"expired", "preference"},
		ReadQuitPreference:  {"preference"},
		WriteQuitPreference: {"expired", "preference"},
	} {
		got := []string{}
		for name, answer := range answers {
			if accepts(kind, answer) {
				got = append(got, name)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s accepts %v", kind, got)
		}
		if !accepts(kind, Lost{}) || accepts(kind, nil) {
			t.Errorf("%s: every effect can be lost, none can answer nothing", kind)
		}
	}
}
