package selection

import (
	"cmp"
	"regexp"
	"strings"
)

// Channel is the feed an installation follows.
type Channel string

const (
	Stable    Channel = "stable"
	OwnerBeta Channel = "owner-beta"
)

// Installed is what the running build says of itself.
type Installed struct{ Version, BuildVersion string }

// Version is a parsed release version. Its numbers stay decimal text without
// leading zeros, so no size of number is refused or rounded.
type Version struct {
	Numbers    [3]string
	Prerelease []string
}

const maxVersionBytes = 128

var (
	versionForm = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9A-Za-z-][0-9A-Za-z-]*))*))?$`)
	numericForm = regexp.MustCompile(`^\d+$`)
	buildForm   = regexp.MustCompile(`^[1-9][0-9]*$`)
)

// ParseVersion admits a semantic version without build metadata.
func ParseVersion(text string) (Version, bool) {
	if len(text) > maxVersionBytes {
		return Version{}, false
	}
	match := versionForm.FindStringSubmatch(text)
	if match == nil {
		return Version{}, false
	}
	version := Version{Numbers: [3]string{match[1], match[2], match[3]}}
	if match[4] != "" {
		version.Prerelease = strings.Split(match[4], ".")
	}
	return version, true
}

// Compare orders two release versions; ok is false unless both are versions.
func Compare(left, right string) (order int, ok bool) {
	a, first := ParseVersion(left)
	b, second := ParseVersion(right)
	if !first || !second {
		return 0, false
	}
	for index := range a.Numbers {
		if order := decimal(a.Numbers[index], b.Numbers[index]); order != 0 {
			return order, true
		}
	}
	// A release follows every prerelease of its own version.
	if len(a.Prerelease) == 0 || len(b.Prerelease) == 0 {
		return cmp.Compare(len(b.Prerelease), len(a.Prerelease)), true
	}
	for index := range min(len(a.Prerelease), len(b.Prerelease)) {
		if order := identifier(a.Prerelease[index], b.Prerelease[index]); order != 0 {
			return order, true
		}
	}
	return cmp.Compare(len(a.Prerelease), len(b.Prerelease)), true
}

// identifier orders two prerelease identifiers: numbers precede words.
func identifier(left, right string) int {
	first, second := numericForm.MatchString(left), numericForm.MatchString(right)
	switch {
	case first && second:
		return decimal(left, right)
	case first:
		return -1
	case second:
		return 1
	}
	return strings.Compare(left, right)
}

// decimal orders two decimals without leading zeros.
func decimal(left, right string) int {
	if order := cmp.Compare(len(left), len(right)); order != 0 {
		return order
	}
	return strings.Compare(left, right)
}

// Holds reports whether a version belongs to the channel. Stable takes no
// prerelease; the owner's beta takes only owner.beta.<number>.
func (c Channel) Holds(version string) bool {
	parsed, ok := ParseVersion(version)
	if !ok {
		return false
	}
	pre := parsed.Prerelease
	switch c {
	case Stable:
		return len(pre) == 0
	case OwnerBeta:
		return len(pre) == 3 && pre[0] == "owner" && pre[1] == "beta" && numericForm.MatchString(pre[2])
	}
	return false
}

// valid is whether anything can be compared with this installation.
func (i Installed) valid() bool {
	_, ok := ParseVersion(i.Version)
	return ok && buildForm.MatchString(i.BuildVersion)
}

// Precedes reports whether a manifest updates this installation: a later
// version and a greater build number, both.
func (i Installed) Precedes(manifest Manifest) bool {
	order, ok := Compare(manifest.Version, i.Version)
	return ok && order > 0 && i.valid() && decimal(manifest.BuildVersion, i.BuildVersion) > 0
}
