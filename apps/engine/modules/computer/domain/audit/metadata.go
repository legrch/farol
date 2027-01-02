package audit

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

const (
	unrepresentable  = "[unrepresentable]"
	unknownWorkspace = "[unknown workspace]"
	textBound        = 16384
	labelLimit       = 160
	pathLimit        = 4096
	// LabelCount is how many workspaces the owner index holds.
	LabelCount = 128
)

// units is the length of text as the files' first writer counted it, in UTF-16
// code units, so that a limit cuts where it always did.
func units(text string) int {
	count := 0
	for _, r := range text {
		count++
		if r > 0xffff {
			count++
		}
	}
	return count
}

func hidden(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

// ownerText is untrusted text as it may be shown: a value that is not a short
// string is not represented, nor one that holds half of a UTF-16 pair, control
// and format characters go, and a long value is cut with an ellipsis inside the
// limit.
func ownerText(raw json.RawMessage, limit int, relative bool) string {
	value, ok := fields.Text(raw)
	if !ok {
		return unrepresentable
	}
	return clean(value, limit, relative)
}

// Path is a relative path as the log may hold it.
func Path(value string) string {
	return clean(value, pathLimit, true)
}

func clean(value string, limit int, relative bool) string {
	// A settings document holds an unpaired UTF-16 half as bytes that are not
	// UTF-8.
	if units(value) > textBound || !utf8.ValidString(value) {
		return unrepresentable
	}
	value = strings.Map(func(r rune) rune {
		if hidden(r) {
			return -1
		}
		return r
	}, value)
	if value == "" {
		return unrepresentable
	}
	if relative && value != "." {
		if strings.HasPrefix(value, "/") || strings.Contains(value, `\`) {
			return unrepresentable
		}
		for _, part := range strings.Split(value, "/") {
			if part == "" || part == "." || part == ".." {
				return unrepresentable
			}
		}
	}
	if units(value) <= limit {
		return value
	}
	var kept strings.Builder
	used := 0
	for _, r := range value {
		width := 1
		if r > 0xffff {
			width = 2
		}
		if used+width > limit-1 {
			break
		}
		used += width
		kept.WriteRune(r)
	}
	return kept.String() + "…"
}

// Label is one approved workspace and the name the owner gave it.
type Label struct {
	WorkspaceID string
	Label       string
}

var workspaceID = regexp.MustCompile(`^[\p{L}\p{M}\p{N} ._()@-]+$`)

// NewLabel is the label of one workspace. An identifier that is not a
// workspace's grants no label.
func NewLabel(id, label string) (Label, bool) {
	if id == "" || units(id) > labelLimit || !workspaceID.MatchString(id) {
		return Label{}, false
	}
	return Label{
		WorkspaceID: id,
		Label:       clean(label, labelLimit, false),
	}, true
}

// Identity binds a stored entry to a configured workspace without its name.
func Identity(id string) string {
	return digest.Of([]byte(id))
}

// Names is a digest of a workspace index, the same for the same names under the
// same identities: by it a reader tells which names rows were resolved under.
// The desktop takes it the same way (apps/desktop/operations/target.ts).
func Names(labels []Label) string {
	parts := make([]string, len(labels))
	for n, label := range labels {
		parts[n] = Identity(label.WorkspaceID) + "\x00" + label.Label + "\x00"
	}
	// By identity alone, the 64 characters in front: two names of one workspace
	// stay as they stand.
	slices.SortStableFunc(parts, func(a, b string) int { return strings.Compare(a[:64], b[:64]) })
	return digest.Of([]byte(strings.Join(parts, "")))
}

// match is the one label that qualifies. An index that names a workspace twice
// establishes no binding.
func match(labels []Label, qualifies func(Label) bool) (Label, bool) {
	var found Label
	count := 0
	for _, label := range labels {
		if qualifies(label) {
			found, count = label, count+1
		}
	}
	return found, count == 1
}
