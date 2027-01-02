package settings

import (
	"os"
	"path/filepath"
	"regexp"
)

// siblings are the names sibling gives. An engine that ends before the rename
// leaves one.
var siblings = regexp.MustCompile(`^\.(?:config\.json|` + heldName + `)\.[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.tmp$`)

// Sweep removes what writes that never ended left beside the document and the
// mark: private files of this user under exactly their names. The caller is the
// only writer of the folder and has begun no write. Where the document itself is
// not there or cannot be read, everything stays: a leftover of either then may
// be the only copy of the owner's settings. What cannot be removed stays too,
// and nothing reads it.
func (f *Repo) Sweep() {
	if saved, err := f.LoadDocument(); err != nil || saved == nil {
		return
	}
	entries, err := os.ReadDir(f.root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !siblings.MatchString(entry.Name()) {
			continue
		}
		if info, err := entry.Info(); err == nil && private(info) {
			_ = os.Remove(filepath.Join(f.root, entry.Name()))
		}
	}
}
