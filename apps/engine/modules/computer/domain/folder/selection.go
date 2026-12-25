package folder

import (
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The characters String.prototype.trim removes.
const space = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

var (
	number     = regexp.MustCompile(`^[0-9]{1,20}$`)
	identifier = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	digest     = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// Label is a folder's name as it is saved: trimmed, and from 1 to 120 of the
// units a JavaScript string counts.
func Label(label string) (string, bool) {
	label = strings.Trim(label, space)
	units := len(utf16.Encode([]rune(label)))
	return label, units >= 1 && units <= 120
}

// Measured reports a device and inode pair a saved folder can carry.
func Measured(identity authority.RootIdentity) bool {
	return number.MatchString(identity.Device) && number.MatchString(identity.Inode)
}

// Identifier reports a version 4 UUID in its lower case form.
func Identifier(id string) bool { return identifier.MatchString(id) }

// Digest reports a SHA-256 written as hex.
func Digest(text string) bool { return digest.MatchString(text) }

// Relative is the path of a chosen file inside its folder. The folder itself
// and anything outside it are no choice. Both paths are canonical, as the
// desktop measured them: one with a "." or ".." element is refused.
func Relative(root, selected string) (string, bool) {
	relative, inside := strings.CutPrefix(selected, strings.TrimSuffix(root, "/")+"/")
	if !inside || relative == "" {
		return "", false
	}
	for element := range strings.SplitSeq(relative, "/") {
		if element == "" || element == "." || element == ".." {
			return "", false
		}
	}
	return relative, true
}
