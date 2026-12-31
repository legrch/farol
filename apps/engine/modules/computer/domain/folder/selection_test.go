package folder

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestALabelIsTrimmedAndBounded(t *testing.T) {
	for name, one := range map[string]struct {
		in, out string
		ok      bool
	}{
		"trimmed":            {"\ufeff  notes\u00a0", "notes", true},
		"empty":              {" \t ", "", false},
		"at the limit":       {strings.Repeat("n", 120), strings.Repeat("n", 120), true},
		"over":               {strings.Repeat("n", 121), strings.Repeat("n", 121), false},
		"two units over":     {strings.Repeat("\U0001F600", 61), strings.Repeat("\U0001F600", 61), false},
		"two units, at most": {strings.Repeat("\U0001F600", 60), strings.Repeat("\U0001F600", 60), true},
	} {
		if out, ok := Label(one.in); out != one.out || ok != one.ok {
			t.Error(name, out, ok)
		}
	}
}

func TestSavedValuesAreRecognised(t *testing.T) {
	if !Measured(authority.RootIdentity{Device: "1", Inode: "18446744073709551615"}) ||
		Measured(authority.RootIdentity{Device: "", Inode: "2"}) || Measured(authority.RootIdentity{Device: "1", Inode: "-2"}) {
		t.Fatal("identity")
	}
	if !Identifier("00000000-0000-4000-8000-000000000001") || Identifier("00000000-0000-1000-8000-000000000001") {
		t.Fatal("identifier")
	}
	if !Digest(strings.Repeat("a", 64)) || Digest(strings.Repeat("A", 64)) {
		t.Fatal("digest")
	}
}

func TestOnlyAFileInsideIsAChoice(t *testing.T) {
	for selected, want := range map[string]string{
		"/root/a/b.txt":  "a/b.txt",
		"/root/a//b":     "",
		"/root/a/./b":    "",
		"/root/..b":      "..b",
		"/root":          "",
		"/root/":         "",
		"/":              "",
		"/rootless/b":    "",
		"/root/../other": "",
		"a/b.txt":        "",
	} {
		got, ok := Relative("/root", selected)
		if got != want || ok != (want != "") {
			t.Error(selected, got, ok)
		}
	}
}

func TestWhatAPickNames(t *testing.T) {
	identity := authority.RootIdentity{Device: "1", Inode: "2"}
	for name, one := range map[string]struct {
		answer   PickAnswer
		root     string
		identity authority.RootIdentity
		want     string
	}{
		"chosen":                    {PickChosen, "/root", identity, ""},
		"cancelled":                 {PickCancelled, "/root", identity, CodeCancelled},
		"cancelled before the rest": {PickCancelled, "root", authority.RootIdentity{}, CodeCancelled},
		"another answer":            {"invalid", "/root", identity, CodeSelection},
		"no answer":                 {"", "/root", identity, CodeSelection},
		"relative":                  {PickChosen, "root", identity, CodeSelection},
		"unmeasured":                {PickChosen, "/root", authority.RootIdentity{}, CodeSelection},
	} {
		if got := PickRefusal(one.answer, one.root, one.identity); got != one.want {
			t.Error(name, got)
		}
	}
}

func TestANilPickIsNoSelection(t *testing.T) {
	var none *Picked
	if code := none.Refusal(); code != CodeSelection {
		t.Fatal(code)
	}
}
