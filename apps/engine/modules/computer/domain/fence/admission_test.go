package fence

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestAdmit(t *testing.T) {
	one, two := Name("1"), Name("2")
	for name, each := range map[string]struct {
		entries []string
		read    Entry
		want    error
	}{
		"nothing":                           {nil, Unreadable, nil},
		"only other entries":                {[]string{Admission, "notes", one + ".9.tmp", History(shellMarker("mine"))}, Unreadable, nil},
		"raised":                            {[]string{one}, Raised, domain.ErrFenceActive},
		"unreadable":                        {[]string{one}, Unreadable, domain.ErrFenceUnread},
		"lowered meanwhile":                 {[]string{one, two}, Gone, nil},
		"a shell marker":                    {[]string{shellMarker("other")}, Gone, domain.ErrFenceUnread},
		"a shell marker outweighs a record": {[]string{one, shellMarker("other")}, Raised, domain.ErrFenceUnread},
	} {
		got := Admit(each.entries, func(string) Entry { return each.read })
		if !errors.Is(got, each.want) || (each.want == nil && got != nil) {
			t.Errorf("%s: %v, want %v", name, got, each.want)
		}
	}
}

func TestAStartRemovesNeitherTheLockNorShellState(t *testing.T) {
	keep := map[string]Operation{Name("1"): {ID: "1"}}
	for _, name := range []string{Name("1"), Admission, shellMarker("c"), History(shellMarker("c"))} {
		if Stale(name, keep) {
			t.Error(name)
		}
	}
	for _, name := range []string{Name("2"), Name("1") + ".4.tmp", "notes"} {
		if !Stale(name, keep) {
			t.Error(name)
		}
	}
}

func TestArchiveMovesMarkersAndRefusesWhatOnlyLooksLikeOne(t *testing.T) {
	if move, interrupted, err := Archive(shellMarker("c")); !move || !interrupted || err != nil {
		t.Fatal("marker")
	}
	if move, interrupted, err := Archive(History(shellMarker("c"))); move || !interrupted || err != nil {
		t.Fatal("history")
	}
	for _, name := range []string{"shell-old", "unresolved-shell-old"} {
		if _, _, err := Archive(name); !errors.Is(err, domain.ErrFenceShell) {
			t.Error(name)
		}
	}
	for _, name := range []string{Name("1"), Admission, "shel", "unresolved-shel"} {
		if move, interrupted, err := Archive(name); move || interrupted || err != nil {
			t.Error(name)
		}
	}
}
