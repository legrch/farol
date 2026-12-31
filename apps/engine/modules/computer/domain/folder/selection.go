package folder

import (
	"regexp"
	"strings"
	"unicode/utf16"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The characters String.prototype.trim removes.
const space = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

var number = regexp.MustCompile(`^[0-9]{1,20}$`)

// ValidAccess accepts only explicit folder permissions.
func ValidAccess(access authority.Access) bool {
	return access == authority.ReadAccess || access == authority.WriteAccess
}

// PickAnswer is what the native folder picker answered.
type PickAnswer string

const (
	PickChosen    PickAnswer = "chosen"
	PickCancelled PickAnswer = "cancelled"
)

// Picked is what the desktop measured at the pick. Root is canonical; it, the
// label and the identity are set where the answer is chosen.
type Picked struct {
	Answer      PickAnswer
	Root, Label string
	Identity    authority.RootIdentity
}

// Refusal is why a pick names no folder, empty when it does.
func (p *Picked) Refusal() string {
	if p == nil {
		return CodeSelection
	}
	return PickRefusal(p.Answer, p.Root, p.Identity)
}

// Facts are the desktop's admissions as it measured them for one call.
type Facts struct {
	// Connecting: the desktop reserved a connector operation.
	Connecting bool
	// Closed: a Quit has closed admission.
	Closed bool
	// Editing: the desktop holds its reservation of a workspace change.
	Editing bool
}

// PickRefusal is why a pick names no folder, empty when it does. A cancelled
// pick is named as such whatever else it carries.
func PickRefusal(answer PickAnswer, root string, identity authority.RootIdentity) string {
	switch {
	case answer == PickCancelled:
		return CodeCancelled
	case answer != PickChosen || !authority.CanonicalPath(root) || !Measured(identity):
		return CodeSelection
	}
	return ""
}

// PickAccess defaults a new pick to read-only. Saved settings and explicit
// changes must still specify a valid permission.
func PickAccess(access authority.Access) (authority.Access, bool) {
	if access == "" {
		access = authority.ReadAccess
	}
	return access, ValidAccess(access)
}

// ValidExclusions requires distinct canonical descendants of the chosen root.
func ValidExclusions(root string, paths []string) bool {
	prefix := strings.TrimSuffix(root, "/") + "/"
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if seen[path] || path == root || !authority.CanonicalPath(path) || !strings.HasPrefix(path, prefix) {
			return false
		}
		seen[path] = true
	}
	return true
}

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
func Identifier(id string) bool {
	return uuid.V4(id)
}

// Digest reports a SHA-256 written as hex.
func Digest(text string) bool {
	return hexdigest.Valid(text)
}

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
