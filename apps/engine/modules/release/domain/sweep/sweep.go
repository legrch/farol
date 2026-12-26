// Package sweep holds the rules of which application images may go once an update
// has settled. Every update leaves a bundle in the folder of its operation and
// every build a private copy of itself, its capture. No earlier version is kept:
// only the installed application and the capture of the running build stay.
// Records and receipts stay too.
package sweep

import (
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

const (
	// Root is the folder of updates in the profile.
	Root = "installed-updates"
	// Captures is the folder in it that has the capture of each build, by digest.
	Captures = "installed-execution"
	// Prefix begins the name that an image has while it is removed.
	Prefix = ".spent-"

	previous = "previous.app"
	staged   = "staged.app"

	completed = "completed"
)

// Bundles are the images an operation may leave. launch-Farol.app is the one
// earlier versions relaunched from.
func Bundles() []string {
	return []string{previous, "failed.app", staged, "launch-Farol.app"}
}

// Finished is whether the operation is over. A journal in any other phase may
// still be resumed.
func Finished(phase string) bool {
	switch phase {
	case completed, "cancelled", "cancel_completed", "rolled_back", "rollback_completed":
		return true
	}
	return false
}

// Image is one image on disk.
type Image struct {
	// Folder has it, by its name in the folder of updates: an operation or Captures.
	Folder string
	// Name is the one that updates know it by.
	Name string
	// Retired is the name it was given to be removed; empty before.
	Retired string
	// Again is whether another image has Name since it was retired.
	Again bool
	// Phase is that of the operation, Build what the capture says it was built as.
	Phase, Build string
	// Digest is what Farol recorded its content to be.
	Digest string
	// Parent is which folder has it, Is which one it is.
	Parent, Is delivery.Identity
}

// Recorded is the digest that Farol recorded for the content of the image, given
// those of the operation. A capture is named by its own. The exchange leaves in the
// operation what is not installed: the application the update came from if it
// completed, else the one it was to bring, whichever name that had when the helper
// ended. launch-Farol.app was only ever a copy of the new one.
func (i Image) Recorded(source, target string) string {
	switch {
	case i.Folder == Captures:
		return i.Name
	case i.Phase == completed && (i.Name == previous || i.Name == staged):
		return source
	}
	return target
}

// Now is the name it has.
func (i Image) Now() string {
	if i.Retired != "" {
		return i.Retired
	}
	return i.Name
}

// Path is where it is below the profile.
func (i Image) Path() string { return i.below(i.Now()) }

func (i Image) below(name string) string { return Root + "/" + i.Folder + "/" + name }

// names are where something may still look for it. A name that another image has
// by now leads there.
func (i Image) names() []string {
	if i.Retired != "" && i.Again {
		return []string{i.Path()}
	}
	return []string{i.Path(), i.below(i.Name)}
}

// Over is whether nothing resumes what left the image.
func (i Image) Over() bool { return i.Folder == Captures || Finished(i.Phase) }

// Needs is whether only the digest of the running build tells which of the images is
// its own. build is what the running build says it is, which its own capture
// repeats: it is enough to keep a single one, never to remove another.
func Needs(images []Image, build string) bool {
	claims := 0
	for _, image := range images {
		switch {
		case image.Retired != "":
		case image.Folder != Captures || image.Build != build:
			return true
		default:
			claims++
		}
	}
	return claims > 1
}

// Own is whether the running build, of that digest, works from the image. One that
// was retired is not: it is another copy.
func (i Image) Own(digest string) bool {
	return i.Retired == "" && i.Folder == Captures && i.Name == digest
}

// NamedIn is whether a saved configuration names the image. What it says of a name
// that another image has by now is about that one.
func (i Image) NamedIn(configuration string) bool {
	if i.Retired != "" && strings.Contains(configuration, i.Retired) {
		return true
	}
	if i.Again {
		return false
	}
	if i.Folder == Captures {
		return strings.Contains(configuration, i.Name)
	}
	return strings.Contains(configuration, i.Folder)
}

// UsedBy is whether a process holds or names the image. What is below the profile
// is plain ASCII, whatever the path of the profile is and however it is printed.
func (i Image) UsedBy(paths []string) bool {
	names := i.names()
	return slices.ContainsFunc(paths, func(path string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return strings.Contains(path, name) })
	})
}
