package task

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// admitted stands for the host identifier rule composition supplies.
func admitted(id string) bool { return id == "host" }

func TestReadRouteNeedsAnAdmittedHost(t *testing.T) {
	if !ReadRoute(admitted, "host", "/fixture/scratch") {
		t.Fatal("canonical route refused")
	}
	for _, host := range []string{"", "other"} {
		if ReadRoute(admitted, host, "/fixture/scratch") {
			t.Fatal("host admitted", host)
		}
	}
}

// The scratch rule is that of a clean absolute path below the root.
func TestReadRouteNeedsACleanPrivateScratch(t *testing.T) {
	for _, scratch := range []string{"", "fixture/scratch", "/", "//", "/fixture/", "/fixture//scratch", "/fixture/./scratch", "/fixture/../scratch",
		"/fixture/scratch ", " /fixture", "/a\x00b", "/" + strings.Repeat("a", 4096), "/.", "/..", "/a/..", "/fixture", "/fixture/scratch", "/a b/c", "/a/.b/..c"} {
		want := Text(scratch, 4096) && strings.TrimSpace(scratch) == scratch && filepath.IsAbs(scratch) && scratch != string(filepath.Separator) && filepath.Clean(scratch) == scratch
		if got := ReadRoute(admitted, "host", scratch); got != want {
			t.Fatal("scratch", scratch, got)
		}
	}
}

func TestReadableRefusesInDoubtWithdrawnAndSupersededVisits(t *testing.T) {
	current := Visit{
		Published: true,
		Selected:  true,
		Fence:     "18446744073709551615",
		Revision:  18446744073709551615,
	}
	if err := Readable(current); err != nil {
		t.Fatal(err)
	}
	// In doubt outranks every other fact.
	if err := Readable(Visit{
		Unknown:     true,
		Exhausted:   true,
		Withdrawing: true,
	}); err != domain.ErrUnknown {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Visit){
		"exhausted":   func(v *Visit) { v.Exhausted = true },
		"withdrawing": func(v *Visit) { v.Withdrawing = true },
		"unpublished": func(v *Visit) { v.Published = false },
		"unselected":  func(v *Visit) { v.Selected = false },
		"superseded":  func(v *Visit) { v.Revision-- },
		"padded":      func(v *Visit) { v.Fence = "01"; v.Revision = 1 },
		"revision":    func(v *Visit) { v.Fence, v.Revision = "0", 0 },
	} {
		v := current
		change(&v)
		if err := Readable(v); err != domain.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}
