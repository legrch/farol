package update

import (
	"reflect"
	"testing"
)

// What each release is to an opted-in owner, by the facts the desktop gives. The
// build that is offered is the one that is downloaded.
func TestWhoSeesAFoundRelease(t *testing.T) {
	const other = "build-a2"
	saved := func(skipped, deferred string) Choices { return Choices{true, skipped, deferred} }
	for name, row := range map[string]struct {
		found      Found
		standing   standing
		phase      Phase
		downloaded string
	}{
		"nothing newer":                           {Found{Choices: saved("2.0.0", "2.0.0")}, absent, Idle, ""},
		"no choice":                               {Found{true, "2.0.0", "build-a", "", "", saved("", "")}, offered, Downloading, "build-a"},
		"the skipped version":                     {Found{true, "2.0.0", "build-a", "", "", saved("2.0.0", "")}, hidden, Idle, ""},
		"another build of the skipped version":    {Found{true, "2.0.0", other, "", "", saved("2.0.0", "")}, hidden, Idle, ""},
		"a new version ends the skip":             {Found{true, "3.0.0", "build-b", "", "", saved("2.0.0", "")}, offered, Downloading, "build-b"},
		"the deferred version":                    {Found{true, "2.0.0", other, "", "", saved("", "2.0.0")}, postponed, Available, ""},
		"a new version after a deferred one":      {Found{true, "3.0.0", "build-b", "", "", saved("", "2.0.0")}, offered, Downloading, "build-b"},
		"the declined build":                      {Found{true, "2.0.0", "build-a", "", "build-a", saved("", "")}, postponed, Available, ""},
		"another build beside the declined":       {Found{true, "2.0.0", other, "", "build-a", saved("", "")}, offered, Downloading, other},
		"that build with its version deferred":    {Found{true, "2.0.0", other, "", "build-a", saved("", "2.0.0")}, postponed, Available, ""},
		"unread choices":                          {Found{true, "2.0.0", "build-a", "", "", Choices{}}, unjudged, Failed, ""},
		"unread choices without a newer release":  {Found{}, unjudged, Failed, ""},
		"the skipped version, deferred before it": {Found{true, "2.0.0", "build-a", "", "", saved("2.0.0", "2.0.0")}, hidden, Idle, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := row.found.standing(); got != row.standing {
				t.Fatalf("standing %d, want %d", got, row.standing)
			}
			for _, kind := range []CommandKind{ManualCheck, ScheduledCheck} {
				h := initialized(t, auto, Restored{})
				h.do(Command{Kind: kind})
				h.answer(Discover, row.found)
				if view := h.state.View(); view.Phase != row.phase || view.Phase == Available && !view.Deferred {
					t.Fatalf("%s: %+v", kind, view)
				}
				if row.downloaded == "" {
					h.sent()
					continue
				}
				h.sent(Transfer)
				if got := h.waiting(Transfer).BuildID; got != row.downloaded {
					t.Fatalf("%s downloads %s", kind, got)
				}
			}
		})
	}
}

// A search that hides or cannot judge a release also takes back the one shown
// before it, so no command reaches either.
func TestAReleaseThatIsNotShownCannotBeChosen(t *testing.T) {
	hiding := foundOf("2.0.0", "build-a2")
	hiding.Choices.SkippedVersion = "2.0.0"
	unread := foundA()
	unread.Choices = Choices{}
	for name, found := range map[string]Found{"hidden": hiding, "unread": unread} {
		h := available(t, off)
		h.do(Command{Kind: Check, Manual: true})
		h.answer(Discover, found)
		for _, kind := range []CommandKind{Download, Skip, Later} {
			h.do(Command{Kind: kind})
			h.sent()
		}
		view := h.state.View()
		if name == "unread" && (view.Code != "UPDATE_PREFERENCES_UNREADABLE" || !view.RecoveryRequired) {
			t.Errorf("%s: %+v", name, view)
		}
	}
}

// Another build took the place of the shown one before the owner skipped it.
func TestSkipOfAnExchangedBuildIsRefused(t *testing.T) {
	h := available(t, auto)
	h.do(Command{Kind: Skip})
	h.answer(SkipBuild, Refused{Code: candidateChangedCode})
	if view := h.state.View(); view.Phase != Failed || view.Code != candidateChangedCode {
		t.Fatalf("%+v", view)
	}
	h.sent()
}

// The owner may still download a postponed release, and gets the shown build.
func TestAPostponedReleaseIsDownloadedOnlyByHand(t *testing.T) {
	found := foundOf("2.0.0", "build-a2")
	found.Choices.DeferredVersion = "2.0.0"
	h := initialized(t, auto, Restored{})
	h.do(Command{Kind: ManualCheck})
	h.answer(Discover, found)
	h.sent()
	h.do(Command{Kind: Download})
	h.sent(Transfer)
	if got := h.waiting(Transfer).BuildID; got != "build-a2" {
		t.Fatal(got)
	}
}

func TestDisplayedChoiceBelongsToOneOfferAndOwner(t *testing.T) {
	if _, ok := NewOwner(Ports{}, ""); ok {
		t.Fatal("owner without a generation")
	}
	open := func(generation string, restored Restored) *harness {
		h := start(t, Ports{})
		var ok bool
		h.state, ok = NewOwner(Ports{}, generation)
		if !ok {
			t.Fatal("missing owner")
		}
		h.do(Command{Kind: Initialize})
		h.answer(RecoverRetained, restored)
		return h
	}
	show := func(h *harness, found Found) string {
		h.do(Command{Kind: Check, Manual: true})
		h.answer(Discover, found)
		key := h.state.View().Offer
		if key == "" {
			t.Fatal("missing offer")
		}
		return key
	}
	stale := func(h *harness, kind CommandKind, key string) {
		t.Helper()
		before := h.state
		out := h.do(Command{Kind: kind, Offer: key})
		if !reflect.DeepEqual(before, h.state) || len(out.Effects) != 0 || len(out.Completed) != 1 || out.Completed[0] != (Completion{Call: h.call, Command: kind}) {
			t.Fatalf("stale %s changed state or issued work: %+v", kind, out)
		}
	}
	for kind, effect := range map[CommandKind]EffectKind{Download: Transfer, Skip: SkipBuild, Later: DeferBuild} {
		h := open("first", Restored{})
		a := show(h, foundA())
		other := open("second", Restored{})
		show(other, foundA())
		stale(other, kind, a)
		b := show(h, foundOf(foundA().Version, "another-build"))
		stale(h, kind, a)
		again := show(h, foundA())
		stale(h, kind, a)
		stale(h, kind, b)
		stale(h, kind, "")
		h.do(Command{Kind: kind, Offer: again})
		h.sent(effect)
		if got := h.waiting(effect).BuildID; got != foundA().BuildID {
			t.Fatal(got)
		}
	}
	download := open("download", Restored{})
	shown := show(download, foundA())
	download.do(Command{Kind: Download, Offer: shown})
	if download.state.View().Offer != "" {
		t.Fatal("downloading still offers a choice")
	}
	download.answer(Transfer, Staged{Package: packageA})
	download.answer(Retain, Done{})
	if download.state.View().Offer == "" {
		t.Fatal("missing retained offer")
	}
	stale(download, Later, shown)
	restored := Restored{Retained: true, Package: packageA}
	before := open("old", restored).state.View()
	h := open("new", restored)
	stale(h, Later, before.Offer)
	stale(h, Later, "")
	key := h.state.View().Offer
	h.do(Command{Kind: Later, Offer: key})
	if key == "" || !h.state.deferredByUser || h.state.View().Offer != key {
		t.Fatal("current Ready choice did not defer the same offer")
	}
}
