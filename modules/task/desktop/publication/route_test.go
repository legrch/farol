package publication

import (
	"strings"
	"testing"
)

func TestValidRoute(t *testing.T) {
	if !ValidRoute("host", "/fixture/scratch") {
		t.Fatal("canonical route refused")
	}
	for _, host := range []string{"", "host\nother", strings.Repeat("h", 121)} {
		if ValidRoute(host, "/fixture/scratch") {
			t.Fatal("host admitted", host)
		}
	}
	for _, scratch := range []string{"", "fixture/scratch", "/", "/fixture/../scratch", "/fixture/scratch ", " /fixture", "/a\x00b", "/" + strings.Repeat("a", 4096)} {
		if ValidRoute("host", scratch) {
			t.Fatal("scratch admitted", scratch)
		}
	}
}
