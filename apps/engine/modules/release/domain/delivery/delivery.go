// Package delivery holds the pure rules of one update between its release being
// found and the owner being offered to restart into it: what the records on disk
// say, when a folder of a download may be removed, and how a step that did not
// succeed is reported.
package delivery

import (
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

const (
	// FolderPrefix begins the name of the folder of one download.
	FolderPrefix = "download-"
	// RemovingSuffix ends the name a folder has while it is removed.
	RemovingSuffix = ".removing"
)

// Producer is the process that downloads, as ps names it.
type Producer struct {
	PID   int64
	Start string
}

// Identity is which folder it was, as decimal numbers.
type Identity struct{ Device, Inode, Birth string }

// Is is whether a cleanup saw that folder.
func (i *Identity) Is(place lease.Place) bool {
	return i != nil && i.Device == strconv.FormatUint(place.Device, 10) && i.Inode == strconv.FormatUint(place.Inode, 10)
}

// Names is whether a recorded identity is that of the folder found now, on the
// device of the update root. macOS may number the same disk anew at a boot, so
// the recorded device is only what an earlier boot said: the inode and the birth
// decide. Without a birth an inode may have been given again, and all must agree.
func (i *Identity) Names(found Identity, device uint64) bool {
	switch {
	case i == nil:
		return false
	case i.Birth == "" || i.Birth == "0":
		return *i == found
	}
	return i.Inode == found.Inode && i.Birth == found.Birth && found.Device == strconv.FormatUint(device, 10)
}

// Step is how far the producer got.
type Step string

// The steps. A record of an old release has none.
const (
	Downloading Step = "downloading"
	Verifying   Step = "verifying"
)

// Folder is the folder of one download. Identity is nil until it was made.
type Folder struct {
	Step     Step
	ID       string
	Producer Producer
	Identity *Identity
}

// Name is its name in the update root.
func (f Folder) Name() string { return FolderPrefix + f.ID }

// Claimable is whether the record says enough to take the folder over once its
// producer ended.
func (f *Folder) Claimable() bool {
	return f != nil && (f.Step == Downloading || f.Step == Verifying)
}

// Intent is the record that a download began. It is written before anything is
// made or asked, and goes when the update is ready or nothing is left of it.
// Folder is nil in the record of an old release. Written is when the record that
// was read had been written, in milliseconds; the record itself does not say it.
type Intent struct {
	BuildID, ArchiveSHA256 string
	Folder                 *Folder
	Written                int64
}

// For is whether the intent is that of the release.
func (i *Intent) For(m selection.Manifest) bool {
	return i != nil && i.Folder != nil && i.BuildID == m.BuildID && i.ArchiveSHA256 == m.ArchiveSha256
}

// Ready is an update that waits for the owner's restart.
type Ready struct {
	Handle, ID string
	Manifest   selection.Manifest
	Notes      string
}

// Image is the captured application whose tools judge a package. App and Digest
// are empty when an installation has none. Slot is where that application is
// installed.
type Image struct{ Extractor, Verifier, Node, App, Digest, Slot string }

// Cleared is what a cleanup of root says about one folder in it. known is false
// unless the cleanup read everything and kept nothing in that folder; present is
// false when there was no such folder.
func Cleared(report lease.Report, root, folder string) (place lease.Place, present, known bool) {
	if report.Root == nil || report.Incomplete() {
		return lease.Place{}, false, false
	}
	for _, skipped := range report.Unscanned {
		if skipped == root || skipped == folder {
			return lease.Place{}, false, false
		}
	}
	for _, kept := range report.Kept {
		if at := strings.LastIndex(kept.Entry, "/"); at >= 0 && kept.Entry[:at] == folder {
			return lease.Place{}, false, false
		}
	}
	for _, scanned := range report.Scanned {
		known = known || scanned.Path == root
		if scanned.Path == folder {
			place, present = scanned, true
		}
	}
	return place, present && known, known
}
