package fence

import (
	"errors"
	"testing"
)

func TestAdmit(t *testing.T) {
	one, two, mine := Name("1"), Name("2"), Shell("mine")
	owns := func(name string) bool { return name == mine }
	for name, each := range map[string]struct {
		entries []string
		read    Entry
		want    error
	}{
		"nothing":                                {nil, Unreadable, nil},
		"only other entries":                     {[]string{Admission, "notes", one + ".9.tmp", History(mine)}, Unreadable, nil},
		"raised":                                 {[]string{one}, Raised, ErrActive},
		"unreadable":                             {[]string{one}, Unreadable, ErrUnread},
		"lowered meanwhile":                      {[]string{one, two}, Gone, nil},
		"own shell":                              {[]string{mine}, Unreadable, nil},
		"own shell, raised":                      {[]string{one, mine}, Raised, ErrActive},
		"a shell nobody owns outweighs a record": {[]string{one, Shell("other")}, Raised, ErrUnread},
	} {
		got := Admit(each.entries, owns, func(string) Entry { return each.read })
		if !errors.Is(got, each.want) || (each.want == nil && got != nil) {
			t.Errorf("%s: %v, want %v", name, got, each.want)
		}
	}
}

func TestAStartRemovesNeitherTheLockNorShellState(t *testing.T) {
	keep := map[string]Operation{Name("1"): {ID: "1"}}
	for _, name := range []string{Name("1"), Admission, Shell("c"), History(Shell("c"))} {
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
	if move, interrupted, err := Archive(Shell("c")); !move || !interrupted || err != nil {
		t.Fatal("marker")
	}
	if move, interrupted, err := Archive(History(Shell("c"))); move || !interrupted || err != nil {
		t.Fatal("history")
	}
	for _, name := range []string{"shell-old", "unresolved-shell-old"} {
		if _, _, err := Archive(name); !errors.Is(err, ErrShell) {
			t.Error(name)
		}
	}
	for _, name := range []string{Name("1"), Admission, "shel", "unresolved-shel"} {
		if move, interrupted, err := Archive(name); move || interrupted || err != nil {
			t.Error(name)
		}
	}
}
