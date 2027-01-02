// Package config removes the two regions left by old Codex profile writers.
// A Go string carries the original bytes, including any invalid UTF-8.
package config

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

type Edit struct {
	Text      string
	Block     bool
	Selection bool
}

type markers struct {
	begin string
	end   string
}

var block = markers{"# BEGIN FAROL MANAGED BLOCK — do not edit by hand", "# END FAROL MANAGED BLOCK"}
var selection = markers{"# BEGIN FAROL MANAGED MODEL_PROVIDER SELECTION — do not edit by hand", "# END FAROL MANAGED MODEL_PROVIDER SELECTION"}

type region struct {
	start   int
	closing int
	end     int
}

// Rollback follows the old selection-first order in memory. An invalid second
// cut therefore leaves even a valid selection untouched on disk.
func Rollback(text string) (Edit, error) {
	inner, outer, err := regions(text)
	if err != nil {
		return Edit{}, err
	}
	edit := Edit{
		Block:     outer != nil,
		Selection: inner != nil,
	}
	nested := inner != nil && outer != nil && inner.start > outer.start && inner.end <= outer.end
	if nested {
		// Early builds put the selection in the block. First lift it in memory.
		lifted := strings.TrimSuffix(text[inner.start:inner.end], "\n")
		text = outer.cut(text, strings.TrimSuffix(lifted, "\r"))
		inner, err = selection.find(text)
		if err != nil {
			return Edit{}, err
		}
	}
	if inner != nil {
		text = inner.cut(text, "")
	}
	if edit.Block && !nested {
		outer, err = block.find(text)
		if err != nil || outer == nil {
			return Edit{}, domain.ErrConfigMalformed
		}
		text = outer.cut(text, "")
	}
	edit.Text = text
	return edit, nil
}

func regions(text string) (*region, *region, error) {
	inner, err := selection.find(text)
	if err != nil {
		return nil, nil, err
	}
	outer, err := block.find(text)
	if err != nil {
		return nil, nil, err
	}
	if inner != nil && outer != nil && inner.start < outer.end && outer.start < inner.end &&
		(inner.start <= outer.start || inner.end > outer.end) {
		return nil, nil, domain.ErrConfigMalformed
	}
	return inner, outer, nil
}

func (m markers) find(text string) (*region, error) {
	if !strings.Contains(text, m.begin) && !strings.Contains(text, m.end) {
		return nil, nil
	}
	var found *region
	for _, t := range scan(text) {
		raw := text[t.start:t.end]
		if !strings.Contains(raw, m.begin) && !strings.Contains(raw, m.end) {
			continue
		}
		if t.kind == 's' && t.closed {
			continue
		}
		if t.kind != '#' || !lineStart(text, t.start) || lineBreak(text[t.end:]) < 0 {
			return nil, domain.ErrConfigMalformed
		}
		switch {
		case raw == m.begin && found == nil:
			found = &region{start: t.start}
		case raw == m.end && found != nil && found.end == 0:
			found.closing = t.start
			found.end = t.end + lineBreak(text[t.end:])
		default:
			return nil, domain.ErrConfigMalformed
		}
	}
	if found != nil && found.end == 0 {
		return nil, domain.ErrConfigMalformed
	}
	return found, nil
}

func lineStart(text string, at int) bool {
	return at == 0 || text[at-1] == '\n'
}

func lineBreak(s string) int {
	switch {
	case s == "":
		return 0
	case strings.HasPrefix(s, "\r\n"):
		return 2
	case s[0] == '\n':
		return 1
	default:
		return -1
	}
}

func (r region) cut(text, lift string) string {
	head, tail := text[:r.start], text[r.end:]
	prefix := strings.TrimSuffix(strings.TrimSuffix(head, "\n"), "\r")
	// At EOF and before a blank line the inserted separator is indistinguishable
	// from a final newline. Prefer round-tripping the original insertion.
	if prefix != "" && (strings.HasSuffix(prefix, "\n") || lineBreak(tail) >= 0) {
		head = prefix
		if lift != "" {
			lift = "\n" + lift
		}
	}
	if lift != "" {
		lift += "\n"
	}
	return head + lift + tail
}
