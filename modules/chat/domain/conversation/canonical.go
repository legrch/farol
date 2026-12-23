package conversation

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	canonicalShape = regexp.MustCompile(`^https://chatgpt\.com/c/[A-Za-z0-9-]{8,128}$`)
	fixtureShape   = regexp.MustCompile(`^/chatgpt/c/[A-Za-z0-9-]{8,128}$`)
	// Plain HTTP to the loopback address, without credentials, and its port.
	loopbackShape = regexp.MustCompile(`^(?i:http)://127\.0\.0\.1(?::([0-9]*))?(?:[/?#].*)?$`)
)

// Canonical reports whether the address is exactly the canonical address of one
// ChatGPT conversation, or of one on the loopback page of an end-to-end test
// when its origin is given. Nothing else is ever opened from a record.
func Canonical(address, fixtureOrigin string) bool {
	if canonicalShape.MatchString(address) {
		return true
	}
	origin := loopbackOrigin(fixtureOrigin)
	path, found := strings.CutPrefix(address, origin)
	return origin != "" && found && fixtureShape.MatchString(path)
}

// loopbackOrigin is the origin of a plain loopback page, or empty for anything
// else.
func loopbackOrigin(value string) string {
	found := loopbackShape.FindStringSubmatch(value)
	switch {
	case found == nil:
		return ""
	case found[1] == "":
		return "http://127.0.0.1"
	}
	port, err := strconv.ParseUint(found[1], 10, 16)
	if err != nil {
		return ""
	}
	if port == 80 {
		return "http://127.0.0.1"
	}
	return "http://127.0.0.1:" + strconv.FormatUint(port, 10)
}
