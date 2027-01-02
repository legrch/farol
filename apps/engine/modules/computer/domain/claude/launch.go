package claude

import (
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Launch identifies the launch file for one generation of the local connector.
type Launch struct {
	File       string
	SHA256     string
	RuntimeID  string
	Generation uint64
}

func (l Launch) Valid() bool {
	return launchPath(l.File) && digest.Valid(l.SHA256) && identity.ValidID(l.RuntimeID) &&
		l.Generation > 0 && l.Generation <= 9007199254740991
}

// launchPath checks the spelling without resolving anything on the host.
func launchPath(file string) bool {
	if len(file) > 4096 || !utf8.ValidString(file) || strings.ContainsRune(file, 0) ||
		!strings.HasPrefix(file, "/") || !strings.HasSuffix(file, "/computer-go-launch.json") {
		return false
	}
	for part := range strings.SplitSeq(file[1:], "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}
