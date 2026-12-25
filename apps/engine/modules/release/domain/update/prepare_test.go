package update

import "testing"

func TestAReplacementNeedsTheExactAdmittedBuild(t *testing.T) {
	h := ready(t, off)
	for _, command := range []Command{
		{Kind: PrepareLocal},
		{Kind: PrepareLocal, Replacing: true},
		{Kind: PrepareLocal, Replacing: true, BuildID: "build-b"},
	} {
		h.do(command)
		h.sent()
	}
	h.do(Command{Kind: PrepareLocal, Replacing: true, BuildID: "build-a"})
	h.sent(Import)
}

func TestAnImportThatRepeatsAnyIdentityIsNotNew(t *testing.T) {
	for name, repeat := range map[string]func(*Package){
		"handle":   func(p *Package) { p.Handle = packageA.Handle },
		"build":    func(p *Package) { p.BuildID = packageA.BuildID },
		"archive":  func(p *Package) { p.ArchiveSHA256 = packageA.ArchiveSHA256 },
		"artifact": func(p *Package) { p.ArtifactSHA256 = packageA.ArtifactSHA256 },
	} {
		h := ready(t, off)
		h.do(Command{Kind: PrepareLocal, Replacing: true, BuildID: "build-a"})
		imported := packageB
		repeat(&imported)
		h.answer(Import, Staged{imported})
		h.sent()
		if view := h.state.View(); view.Code != "UPDATE_LOCAL_CANDIDATE_NOT_NEW" || !view.RecoveryRequired {
			t.Errorf("%s: %+v", name, view)
		}
	}
}

func TestWithoutAnImporterNothingIsSent(t *testing.T) {
	h := start(t, Ports{})
	h.do(Command{Kind: Initialize})
	h.answer(RecoverRetained, Restored{})
	h.do(Command{Kind: PrepareLocal})
	h.sent()
	if h.state.View().Code != localUnavailable {
		t.Fatalf("%+v", h.state.View())
	}
}

// An import asks nobody: its refusal shows its end and limits no check.
func TestAnImportSetsNoLimit(t *testing.T) {
	h := initialized(t, off, Restored{})
	h.do(Command{Kind: PrepareLocal})
	h.answer(Import, Refused{Code: "UPDATE_RATE_LIMITED", RetryAt: 5_000})
	if view := h.state.View(); view.RetryAt != 5_000 {
		t.Fatalf("%+v", view)
	}
	h.do(Command{Kind: Check, Manual: true})
	h.sent(Discover)
}
