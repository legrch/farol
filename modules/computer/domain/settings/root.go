package settings

import (
	"slices"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// The credential stores under the owner's home. A folder that is one of them or
// lies inside one can never be approved, because no restriction relative to it
// could name the store that encloses it. A folder that encloses a store is
// allowed; the runtime denies the store inside it.
var stores = []string{
	".ssh",
	".aws",
	".gnupg",
	".git-credentials",
	".netrc",
	".npmrc",
	".pypirc",
	".docker/config.json",
	".kube/config",
	"Library/Keychains",
}

// Protected says whether root is a credential store of home or inside one.
func Protected(root, home string) bool {
	parts := components(root)
	return slices.ContainsFunc(stores, func(store string) bool {
		prefix := append(components(home), strings.Split(store, "/")...)
		if len(prefix) > len(parts) {
			return false
		}
		for i, part := range prefix {
			if folded(part) != folded(parts[i]) {
				return false
			}
		}
		return true
	})
}

func components(path string) []string {
	return slices.DeleteFunc(strings.Split(path, "/"), func(part string) bool { return part == "" })
}

// folded compares names as macOS volumes do, ignoring case and normalisation.
// Lower case alone is not enough: the long s and the sharp s name the same files
// as "s" and "ss", so names are upper-cased first.
func folded(part string) string {
	return cases.Lower(language.Und).String(cases.Upper(language.Und).String(norm.NFC.String(part)))
}
