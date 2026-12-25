package selection

import (
	"regexp"
	"strings"
)

// Source is who is asked for an address first.
type Source uint8

const (
	// SourceNone is an address no request is ever made to.
	SourceNone Source = iota
	// SourcePage is a page of the release list. GitHub answers it itself.
	SourcePage
	// SourceAsset is a file of a release. GitHub may answer once from its asset
	// host.
	SourceAsset
)

var fileForm = regexp.MustCompile(`^v[0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)

// SourceOf admits an address exactly as the rules here write it.
func SourceOf(url string) Source {
	for index := range maxPages {
		if url == pageURL(index) {
			return SourcePage
		}
	}
	file, found := strings.CutPrefix(url, "https://github.com/"+repository+"/releases/download/")
	if found && fileForm.MatchString(file) {
		return SourceAsset
	}
	return SourceNone
}

// Ceiling is the most bytes a document at that source may ever have; an
// archive has its own, MaxArchiveBytes.
func (s Source) Ceiling() int64 {
	switch s {
	case SourcePage:
		return maxPageBytes
	case SourceAsset:
		return maxManifestBytes
	}
	return 0
}

// MaxArchiveBytes bounds an archive, whatever its manifest says.
const MaxArchiveBytes = maxArchiveBytes

// Hosted is whether a redirect leads to a file on GitHub's asset host. Only
// printable ASCII is an address: nothing is escaped or repaired first.
func Hosted(location string) bool {
	path, found := strings.CutPrefix(location, assetHost)
	return found && path != "" && path[0] != '?' &&
		!strings.ContainsFunc(location, func(r rune) bool { return r <= ' ' || r > '~' || r == '#' || r == '\\' })
}
