package claude

import (
	"strings"
	"testing"
)

func TestLaunchValid(t *testing.T) {
	const name = "/computer-go-launch.json"
	long := "/" + strings.Repeat("x", 4095-len(name)) + name
	hash := strings.Repeat("ab", 32)
	for _, value := range []Launch{
		{name, hash, "a", 1},
		{long, hash, "runtime:1/2", 9007199254740991},
	} {
		if !value.Valid() {
			t.Fatalf("refused a valid launch of path length %d", len(value.File))
		}
	}
	for _, file := range []string{"", "rel" + name, "/other.json", "/a/." + name, "/a/.." + name, "/a/" + name, "/a\x00" + name, "/\xff" + name, long + "x" + name} {
		if (Launch{file, hash, "a", 1}).Valid() {
			t.Errorf("accepted invalid file %q", file)
		}
	}
	for _, value := range []Launch{
		{name, hash[1:], "a", 1},
		{name, strings.ToUpper(hash), "a", 1},
		{name, strings.Repeat("g", 64), "a", 1},
		{name, hash, "-runtime", 1},
		{name, hash, strings.Repeat("a", 129), 1},
		{name, hash, "a", 0},
		{name, hash, "a", 9007199254740992},
	} {
		if value.Valid() {
			t.Errorf("accepted %+v", value)
		}
	}
}
