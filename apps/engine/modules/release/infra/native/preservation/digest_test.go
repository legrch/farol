//go:build darwin || linux

package preservation

import (
	"crypto/sha256"
	"reflect"
	"testing"
)

// Fixed vectors generated independently with Node 24.20.0 JSON.stringify and crypto.
func TestDigestNodeVectors(t *testing.T) {
	d := newDigest()
	if err := d.directory("", 0700); err != nil {
		t.Fatal(err)
	}
	if got, want := d.finish(), "82b3fd03c6409ce76b2b1eccf84a1c873dd3d3d80e644decd1082ff1afb9515c"; got != want {
		t.Fatalf("root: %s != %s", got, want)
	}
	d = newDigest()
	for _, err := range []error{
		d.directory("", 0755),
		d.file("a\n\"\\\x01\u2028\u2029<>&😀é", 0644, sha256.Sum256([]byte("hello"))),
		d.link("link", 0777, []byte{0xff, 0, 0x80, '/'}),
		d.directory("子", 017777),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got, want := d.finish(), "749d718a4a15771821f362f596d0df35ebf0a09ed17451cf130e083ae1391c87"; got != want {
		t.Fatalf("tree: %s != %s", got, want)
	}
}

func TestDigestRejectsInvalidNamesWithoutMutation(t *testing.T) {
	d := newDigest()
	before := d.finish()
	for _, name := range []string{"bad\xff", "bad\ufffd"} {
		if err := d.directory(name, 0700); err == nil {
			t.Fatalf("accepted %q", name)
		}
		if d.finish() != before {
			t.Fatal("invalid record changed digest")
		}
	}
}

func TestSortNamesUsesUTF16(t *testing.T) {
	names := []string{"\ue000", "😀", "z", "é", "a", "𝄞"}
	sortNames(names)
	want := []string{"a", "z", "é", "𝄞", "😀", "\ue000"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("got %q, want %q", names, want)
	}
}
