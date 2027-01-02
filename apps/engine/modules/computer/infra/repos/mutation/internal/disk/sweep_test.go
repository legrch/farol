//go:build darwin || linux

package disk

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// Only the name stage gives its file is a stage name.
func TestStagedKeyReadsOnlyTheNameOfAStage(t *testing.T) {
	key := strings.Repeat("a", 64) + ".json"
	if got := stagedKey("." + key + stageMark + "0011223344556677"); got != key {
		t.Fatal(got)
	}
	for _, name := range []string{key, "." + key, key + stageMark + "0011223344556677", "." + key + stageMark + "1", "." + key + stageMark + "001122334455667G"} {
		if got := stagedKey(name); got != "" {
			t.Fatal(name, got)
		}
	}
}

// A listing of record names and nothing else says so; a name of any other kind
// gives neither leftovers nor that answer.
func TestLeftoversNameARecordOnlyListing(t *testing.T) {
	for name, c := range map[string]struct {
		extra string
		named bool
	}{
		"records only": {named: true},
		"foreign name": {extra: "notes"},
	} {
		t.Run(name, func(t *testing.T) {
			root := settledNativeFixtureForRecords(t, settledRecords(2))
			if c.extra != "" {
				write(t, filepath.Join(root.Path, "mutations", c.extra), []byte("x"), 0600)
			}
			d, err := OpenNative(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if found, named := d.Leftovers(context.Background()); len(found) != 0 || named != c.named {
				t.Fatal(len(found), named)
			}
		})
	}
}
