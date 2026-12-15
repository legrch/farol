package cli

import (
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

func TestBinding(t *testing.T) {
	const build = "build-1"
	valid := func() []string {
		return []string{"--profile", "p1", "--profile-root", "/private/tmp/Farol Dev/farol-state/go-core", "--profile-device", "1", "--profile-inode", "2", "--expected-build", build}
	}
	got, ok := Binding(valid(), build)
	if want := (profile.Binding{ProfileID: "p1", Root: "/private/tmp/Farol Dev/farol-state/go-core", Device: 1, Inode: 2}); !ok || got != want {
		t.Fatalf("Binding = %+v, %v", got, ok)
	}
	reordered := []string{"--expected-build", build, "--profile-inode", "2", "--profile-device", "1", "--profile-root", "/private/tmp/Farol Dev/farol-state/go-core", "--profile", "p1"}
	if again, ok := Binding(reordered, build); !ok || again != got {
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
		if b, ok := Binding(args, build); ok {
			t.Errorf("%s: accepted %+v", name, b)
		}
	}
	if _, ok := Binding(valid(), ""); ok {
		t.Error("an empty expected build matched")
	}
}
