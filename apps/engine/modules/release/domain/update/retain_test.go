package update

import "testing"

func TestAVerifiedPackageIsRetainedAfterClose(t *testing.T) {
	h := available(t, off)
	h.do(Command{Kind: Download})
	h.do(Command{Kind: Close})
	h.answer(Transfer, Staged{packageA})
	h.sent(Retain)
	if len(h.done) != 0 {
		t.Fatalf("closed before retention: %+v", h.done)
	}
	h.answer(Retain, Done{})
	if len(h.done) != 2 || h.state.View().Phase != Downloading {
		t.Fatalf("%+v %+v", h.done, h.state.View())
	}
}

// The two deliberate differences from TypeScript, over every unresolved code.
func TestAnUnresolvedStagingRefusalIsFencedWithoutTheFlag(t *testing.T) {
	codes := append([]string{"UPDATE_X_UNKNOWN"}, unresolvedStages...)
	for _, code := range codes {
		for _, requirement := range []Requirement{Unstated, NotRequired} {
			for _, at := range []EffectKind{Transfer, Retain} {
				h := initialized(t, off, Restored{RollbackVersion: "1.0.0"})
				h.do(Command{Kind: Check, Manual: true})
				h.answer(Discover, foundA())
				h.do(Command{Kind: Download})
				if at == Retain {
					h.answer(Transfer, Staged{packageA})
				}
				h.answer(at, Refused{Code: code, Recovery: requirement})
				if view := h.state.View(); !view.RecoveryRequired || view.RollbackVersion != "" {
					t.Errorf("%s %s: %+v", at, code, view)
				}
			}
		}
	}
}

func TestAKnownRefusalOfAFirstDownloadKeepsTheRollback(t *testing.T) {
	h := initialized(t, off, Restored{RollbackVersion: "1.0.0"})
	h.do(Command{Kind: Check, Manual: true})
	h.answer(Discover, foundA())
	h.do(Command{Kind: Download})
	h.answer(Transfer, Refused{Code: "UPDATE_CHECKSUM_MISMATCH"})
	if view := h.state.View(); view.RecoveryRequired || view.RollbackVersion != "1.0.0" {
		t.Fatalf("%+v", view)
	}
}
