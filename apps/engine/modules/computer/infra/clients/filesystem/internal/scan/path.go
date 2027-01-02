package scan

import (
	"bytes"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

type searchIgnoreRule struct {
	base          string
	pattern       string
	expression    *regexp.Regexp
	negated       bool
	directoryOnly bool
	anchored      bool
}

// AncestorRules reads the ignore rules from the root down to parts.
func (s *Search) AncestorRules(parts []string) ([]searchIgnoreRule, error) {
	var rules []searchIgnoreRule
	for depth := 0; depth <= len(parts); depth++ {
		fd, err := walk.Walk(s.Root, parts[:depth])
		if err != nil {
			return nil, err
		}
		rules, err = s.ignoreRules(fd, strings.Join(parts[:depth], "/"), rules)
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
	}
	return rules, nil
}
func (s *Search) ignoreRules(fd int, base string, inherited []searchIgnoreRule) ([]searchIgnoreRule, error) {
	rules := append([]searchIgnoreRule(nil), inherited...)
	target := ".gitignore"
	if base != "" {
		target = base + "/" + target
	}
	parts := strings.Split(target, "/")
	// Ignore metadata never bypasses exclusions or exact-file policy.
	if s.Policy.Denies(parts) || !s.Policy.PermitsFile(target) {
		s.Result.ScanLimited = true
		return rules, nil
	}
	var listed unix.Stat_t
	if err := unix.Fstatat(fd, ".gitignore", &listed, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return rules, nil
		}
		return nil, traversalError(err, "WORKSPACE_RACE_DETECTED")
	}
	if listed.Mode&unix.S_IFMT != unix.S_IFREG || listed.Nlink != 1 {
		s.Result.ScanLimited = true
		return rules, nil
	}
	raw, err := s.readSearchBytes(fd, ".gitignore", searchIgnoreBytes, false)
	// A file the account cannot open gives no rules. One that changed or went
	// away while it was read tells nothing about what it covers: its directory
	// is a gap below the selected path, and refuses from the selected one up.
	if s.unreadable(err) {
		return rules, nil
	}
	if err != nil {
		return nil, err
	}
	if raw == nil || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		s.Result.ScanLimited = true
		return rules, nil
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if err := s.checkpoint(); err != nil {
			return nil, err
		}
		if s.stop {
			break
		}
		line = strings.TrimSuffix(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rule, ok := searchIgnore(base, line)
		if !ok {
			s.Result.ScanLimited = true
			continue
		}
		if len(rules) >= searchIgnoreRules {
			s.Result.ScanLimited = true
			s.stop = true
			break
		}
		rules = append(rules, rule)
	}
	return rules, nil
}
func searchIgnore(base, pattern string) (searchIgnoreRule, bool) {
	rule := searchIgnoreRule{base: base}
	if strings.HasPrefix(pattern, "!") {
		rule.negated = true
		pattern = pattern[1:]
	}
	rule.directoryOnly = strings.HasSuffix(pattern, "/")
	rule.anchored = strings.HasPrefix(pattern, "/")
	pattern = strings.Trim(pattern, "/")
	if pattern == "" || strings.ContainsAny(pattern, "\\\x00") || len(pattern) > 4096 {
		return rule, false
	}
	for _, part := range strings.Split(pattern, "/") {
		if part == "" || part == "." || part == ".." {
			return rule, false
		}
	}
	var translated strings.Builder
	translated.WriteString("^(?:")
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				for i+1 < len(pattern) && pattern[i+1] == '*' {
					i++
				}
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					translated.WriteString("(?:.*/)?")
					i++
				} else {
					translated.WriteString(".*")
				}
			} else {
				translated.WriteString("[^/]*")
			}
		case '?':
			translated.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end < 0 {
				return rule, false
			}
			end += i + 1
			body := pattern[i+1 : end]
			if body == "" {
				return rule, false
			}
			if body[0] == '!' {
				body = "^" + body[1:]
			} else if body[0] == '^' {
				body = "\\" + body
			}
			translated.WriteString("[" + body + "]")
			i = end
		default:
			translated.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	translated.WriteString(")$")
	expression, err := regexp.Compile(translated.String())
	if err != nil {
		return rule, false
	}
	rule.pattern = pattern
	rule.expression = expression
	return rule, true
}

// namedFolderRules is the rules that hold below a folder a request names. A
// request that names an excluded folder asks for what is in it, so no rule that
// empties that folder, matching any name directly in it, holds there. The folder
// is excluded when it or a folder above it is, when a rule of a folder above
// empties it by its path, or when its own .gitignore empties it with no
// exception. In every other folder a rule for every name stays with its
// exceptions: together they say what to search.
func namedFolderRules(rules []searchIgnoreRule, parts []string) []searchIgnoreRule {
	folder := strings.Join(parts, "/")
	excluded := false
	for depth := range parts {
		excluded = excluded || searchIgnored(rules, strings.Join(parts[:depth+1], "/"), true)
	}
	// No name on disk holds a NUL, so only a pattern for any name matches one.
	empties := func(rule searchIgnoreRule) bool {
		last := rule.pattern[strings.LastIndexByte(rule.pattern, '/')+1:]
		return !rule.negated && !rule.directoryOnly && (last == "*" || last == "**") &&
			searchIgnored([]searchIgnoreRule{rule}, folder+"/\x00", false)
	}
	own, exception := false, false
	for _, rule := range rules {
		if rule.base == folder {
			own, exception = own || empties(rule), exception || rule.negated
		} else if strings.Trim(rule.pattern[:max(strings.LastIndexByte(rule.pattern, '/'), 0)], "*/") != "" {
			excluded = excluded || empties(rule)
		}
	}
	if !excluded && (!own || exception) {
		return rules
	}
	return slices.DeleteFunc(slices.Clone(rules), empties)
}

func searchIgnored(rules []searchIgnoreRule, relative string, directory bool) bool {
	ignored := false
	for _, rule := range rules {
		local := relative
		if rule.base != "" {
			if !strings.HasPrefix(relative, rule.base+"/") {
				continue
			}
			local = strings.TrimPrefix(relative, rule.base+"/")
		}
		if local == "" || rule.directoryOnly && !directory {
			continue
		}
		// A rule without a slash is about a name. The folders above were judged
		// when the walk met them, or passed over because a request named one, so
		// only the last name is matched here.
		if !rule.anchored && !strings.Contains(rule.pattern, "/") {
			local = local[strings.LastIndexByte(local, '/')+1:]
		}
		if rule.expression.MatchString(local) {
			ignored = !rule.negated
		}
	}
	return ignored
}
