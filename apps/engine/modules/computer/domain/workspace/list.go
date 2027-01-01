package workspace

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ListLimit is the largest number of entries in one folder listing.
const ListLimit = 500

// Names accepts unique file and folder names. A trailing slash marks a folder
// and is not part of its name or its byte count.
func Names(entries []string) bool {
	if len(entries) > ListLimit {
		return false
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		name := strings.TrimSuffix(entry, "/")
		if len(name) > 255 || !mutation.RelativePath(name) || strings.Contains(name, "/") || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}
