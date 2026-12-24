package profile

import (
	"strings"
	"testing"
)

func TestProfileBindingParsing(t *testing.T) {
	_, binding := newProfileDouble()
	for _, id := range []string{"A", "profile-1._:/Z", strings.Repeat("a", 120)} {
		candidate := binding
		candidate.ProfileID = id
		if !ValidBinding(candidate) {
			t.Fatalf("canonical exact ID rejected: %q", id)
		}
	}
	for _, id := range []string{"", ".profile", "_profile", " profile", "profile ", "é", "a\x00b", "a\\b", strings.Repeat("a", 121), strings.Repeat("a", 128)} {
		candidate := binding
		candidate.ProfileID = id
		d, _ := newProfileDouble()
		q, err := qualify(candidate, d)
		if q != nil || len(d.opened) != 0 {
			t.Fatal("invalid ID performed IO")
		}
		requireProfileFailure(t, err, Invalid)
	}
	for _, path := range []string{"", "/", "profiles/selected", "/profiles//selected", "/profiles/./selected", "/profiles/../selected", "/profiles/selected/", "/profiles/\x00selected", "/profiles/\nselected", "/" + strings.Repeat("a", 256), "/" + string([]byte{255}), "/" + strings.Repeat("a/", 2048) + "a"} {
		candidate := binding
		candidate.Root = path
		d, _ := newProfileDouble()
		q, err := qualify(candidate, d)
		if q != nil || len(d.opened) != 0 {
			t.Fatal("invalid path performed IO")
		}
		requireProfileFailure(t, err, Invalid)
	}
	for _, field := range []string{"device", "inode"} {
		candidate := binding
		if field == "device" {
			candidate.Device = 0
		} else {
			candidate.Inode = 0
		}
		d, _ := newProfileDouble()
		_, err := qualify(candidate, d)
		requireProfileFailure(t, err, Invalid)
		if len(d.opened) != 0 {
			t.Fatal("missing trusted identity performed IO")
		}
	}
}

func TestParseBinding(t *testing.T) {
	const build = "build-1"
	valid := func() []string {
		return []string{"--profile", "p1", "--profile-root", "/private/tmp/Farol Dev/farol-state/go-core", "--profile-device", "1", "--profile-inode", "2", "--expected-build", build}
	}
	got, ok := ParseBinding(valid(), build)
	if want := (Binding{ProfileID: "p1", Root: "/private/tmp/Farol Dev/farol-state/go-core", Device: 1, Inode: 2}); !ok || got != want {
		t.Fatalf("ParseBinding = %+v, %v", got, ok)
	}
	reordered := []string{"--expected-build", build, "--profile-inode", "2", "--profile-device", "1", "--profile-root", "/private/tmp/Farol Dev/farol-state/go-core", "--profile", "p1"}
	if again, ok := ParseBinding(reordered, build); !ok || again != got {
		t.Fatalf("reordered flags = %+v, %v", again, ok)
	}
	edit := func(index int, value string) []string {
		args := valid()
		args[index] = value
		return args
	}
	for name, args := range map[string][]string{
		"nil":                nil,
		"short":              valid()[:8],
		"long":               append(valid(), "--x", "y"),
		"odd":                append(valid()[:9], "--x"),
		"wrong build":        edit(9, build+"-other"),
		"duplicate flag":     edit(8, "--profile"),
		"unknown flag":       edit(8, "--build"),
		"single dash":        edit(0, "-profile"),
		"empty value":        edit(1, ""),
		"device zero":        edit(5, "0"),
		"device padded":      edit(5, "01"),
		"device signed":      edit(5, "+1"),
		"device overflow":    edit(5, "18446744073709551616"),
		"inode not decimal":  edit(7, "0x2"),
		"inode zero":         edit(7, "0"),
		"relative root":      edit(3, "go-core"),
		"unclean root":       edit(3, "/private/tmp/../tmp/go-core"),
		"invalid profile id": edit(1, "bad id"),
	} {
		if b, ok := ParseBinding(args, build); ok {
			t.Errorf("%s: accepted %+v", name, b)
		}
	}
	if _, ok := ParseBinding(valid(), ""); ok {
		t.Error("an empty expected build matched")
	}
}
