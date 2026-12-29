// Package output projects bounded excerpts for local Activity. Masking cannot
// detect every unknown secret or personal value.
package output

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

const sourceLimit = 64 * 1024
const excerptLimit = 2 * 1024
const entryLimit = 12 * 1024

// Conservative whole-field masking retains ordinary diagnostic output while
// avoiding unqualified substring parsing of shell, URLs, headers, or credentials.
var sensitive = regexp.MustCompile(`(?i)(authorization|set-cookie|cookie\s*[:=]|bearer\s+|basic\s+|password|passwd|passphrase|secret|credential|api[_-]?key|\btoken\b|(?:^|[\s;&|])--?(?:auth|user)\b|(?:^|[\s;&|])-u(?:\s|=|[^\s-])|access[_-]?token|refresh[_-]?token|private[_ -]?key|base64\s+(--decode|-d)|-----begin [a-z ]*private key-----|[a-z][a-z0-9+.-]*://[^/\s]+@|[?&](token|key|auth|password)=|\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})`)
var opaqueHex = regexp.MustCompile(`(?i)\b[0-9a-f]{96,}\b`)
var opaqueBase64 = regexp.MustCompile(`[A-Za-z0-9+/]{96,}={0,2}`)
var inlineInterpreter = regexp.MustCompile(`(?:^|[\s;&|()])(?:[^\s;&|()]*/)?(?:python[0-9.]*|node|ruby|perl|bash|sh|zsh)[^\n]*\s+-[A-Za-z]*[ce][^\s]*`)

// Long encoded material can contain secrets even without a recognizable key.
// Preserve ordinary long identifiers unless they have base64-like mixed classes.
func hasOpaqueEncoding(value string) bool {
	for _, part := range opaqueHex.FindAllString(value, -1) {
		var seen [256]bool
		distinct := 0
		for i := 0; i < len(part); i++ {
			if !seen[part[i]] {
				seen[part[i]] = true
				distinct++
			}
		}
		if distinct >= 4 {
			return true
		}
	}
	for _, part := range opaqueBase64.FindAllString(value, -1) {
		var lower, upper, digit, special bool
		for _, ch := range part {
			switch {
			case ch >= 'a' && ch <= 'z':
				lower = true
			case ch >= 'A' && ch <= 'Z':
				upper = true
			case ch >= '0' && ch <= '9':
				digit = true
			default:
				special = true
			}
		}
		if (lower && upper && digit) || special {
			return true
		}
	}
	return false
}

func empty(state, reason string) processdomain.AuditExcerpt {
	return processdomain.AuditExcerpt{State: state, Reason: reason}
}

// Source holds one complete field until the application runs its scalar filter.
type Source struct {
	value     string
	rejection processdomain.AuditExcerpt
}

func Command(value string) Source {
	return prepare(value, true)
}

func Stream(value []byte) Source {
	if len(value) > sourceLimit {
		return Source{rejection: empty("withheld", "source_too_large")}
	}
	return prepare(string(value), false)
}

func prepare(value string, command bool) Source {
	if !utf8.ValidString(value) {
		return Source{rejection: empty("withheld", "invalid_utf8")}
	}
	if len(value) > sourceLimit {
		return Source{rejection: empty("withheld", "source_too_large")}
	}
	for _, r := range value {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return Source{rejection: empty("withheld", "ambiguous_control")}
		}
	}
	if command && (strings.ContainsAny(value, "\n\r") || strings.Contains(value, "<<") || inlineInterpreter.MatchString(value)) {
		return Source{rejection: empty("withheld", "inline_body")}
	}
	return Source{value: value}
}

func (s Source) Rejection() processdomain.AuditExcerpt {
	return s.rejection
}

func (s Source) Masked() string {
	if sensitive.MatchString(s.value) || hasOpaqueEncoding(s.value) {
		return "[REDACTED]"
	}
	return s.value
}

// Filtered validates the entire result before shortening it at a rune boundary.
func Filtered(filtered string) processdomain.AuditExcerpt {
	if !utf8.ValidString(filtered) || len(filtered) > sourceLimit || sensitive.MatchString(filtered) || hasOpaqueEncoding(filtered) {
		return empty("unavailable", "filter_failed")
	}
	for _, r := range filtered {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return empty("unavailable", "filter_failed")
		}
	}
	if len(filtered) <= excerptLimit {
		return processdomain.AuditExcerpt{State: "filtered", Text: filtered}
	}
	end := excerptLimit
	for end > 0 && !utf8.ValidString(filtered[:end]) {
		end--
	}
	return processdomain.AuditExcerpt{State: "filtered-truncated", Text: filtered[:end]}
}

// Capture describes how much of the original process output was collected.
type Capture struct {
	Stdout, Stderr                                                               []byte
	OutputDrained, OutputLimited                                                 bool
	StdoutOffset, StderrOffset, StdoutNext, StderrNext, StdoutBytes, StderrBytes uint64
}

func (in Capture) Complete() bool {
	return in.OutputDrained && !in.OutputLimited &&
		in.StdoutOffset == 0 && in.StderrOffset == 0 &&
		in.StdoutNext == uint64(len(in.Stdout)) && in.StderrNext == uint64(len(in.Stderr)) &&
		in.StdoutBytes == in.StdoutNext && in.StderrBytes == in.StderrNext
}

func Fits(size int) bool {
	return size <= entryLimit
}

func WithoutStreams(details processdomain.AuditDetails) processdomain.AuditDetails {
	if details.Stdout.State == "filtered" || details.Stdout.State == "filtered-truncated" {
		details.Stdout = empty("withheld", "entry_limit")
	}
	if details.Stderr.State == "filtered" || details.Stderr.State == "filtered-truncated" {
		details.Stderr = empty("withheld", "entry_limit")
	}
	return details
}

func WithoutCommand(details processdomain.AuditDetails) processdomain.AuditDetails {
	details.Command = empty("withheld", "entry_limit")
	return details
}
