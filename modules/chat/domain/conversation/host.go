package conversation

import (
	"net/netip"
	"strconv"
	"strings"
)

// authorityParses reports whether a browser's URL parser reads the host and
// port of an address that has a scheme. Those are all it can refuse in one, and
// TypeScript's schema refuses what the parser does.
//
// One part is stricter here: a web host with a character outside ASCII or with
// an `xn--` label is refused although a parser may read it. The tables that
// decide it are not restated, and the addresses ever opened are ChatGPT's and
// the loopback fixture's.
func authorityParses(address string) bool {
	scheme, rest, _ := strings.Cut(strings.TrimRightFunc(address, func(r rune) bool { return r <= ' ' }), ":")
	switch strings.ToLower(scheme) {
	case "http", "https", "ws", "wss", "ftp":
		host, ok := hostOf(upTo(strings.TrimLeft(rest, `/\`), `/\?#`))
		return ok && host != "" && webHost(host)
	case "file":
		if len(rest) < 2 || !strings.ContainsRune(`/\`, rune(rest[0])) || !strings.ContainsRune(`/\`, rune(rest[1])) {
			return true
		}
		host := upTo(rest[2:], `/\?#`)
		drive := len(host) == 2 && (host[1] == ':' || host[1] == '|') &&
			(host[0]|0x20) >= 'a' && (host[0]|0x20) <= 'z'
		return host == "" || drive || webHost(host)
	}
	after, authority := strings.CutPrefix(rest, "//")
	if !authority {
		return true
	}
	host, ok := hostOf(upTo(after, "/?#"))
	if strings.HasPrefix(host, "[") {
		return ok && bracketed(host)
	}
	return ok && !strings.ContainsAny(host, "\x00 #/:<>?@[\\]^|")
}

func upTo(text, ends string) string {
	if at := strings.IndexAny(text, ends); at >= 0 {
		return text[:at]
	}
	return text
}

// hostOf takes the credentials and the port off an authority. It refuses a port
// that is none, and either of the two without a host.
func hostOf(authority string) (string, bool) {
	at := strings.LastIndexByte(authority, '@')
	host, inside, colon := authority[at+1:], false, -1
	for index := 0; index < len(host) && colon < 0; index++ {
		switch host[index] {
		case '[':
			inside = true
		case ']':
			inside = false
		case ':':
			if !inside {
				colon = index
			}
		}
	}
	if colon >= 0 {
		port := host[colon+1:]
		host = host[:colon]
		if _, err := strconv.ParseUint(port, 10, 16); port != "" && err != nil {
			return "", false
		}
	}
	return host, host != "" || at < 0 && colon < 0
}

// webHost is the host of a web or file address.
func webHost(host string) bool {
	if strings.HasPrefix(host, "[") {
		return bracketed(host)
	}
	name := unescape(host)
	for index := range len(name) {
		if name[index] <= ' ' || name[index] >= 0x7f || strings.IndexByte(`#/:<>?@[\]^|%`, name[index]) >= 0 {
			return false
		}
	}
	labels := strings.Split(strings.ToLower(name), ".")
	for _, label := range labels {
		if strings.HasPrefix(label, "xn--") {
			return false
		}
	}
	return numbered(labels)
}

func bracketed(host string) bool {
	inner, closed := strings.CutSuffix(strings.TrimPrefix(host, "["), "]")
	address, err := netip.ParseAddr(inner)
	return closed && err == nil && address.Is6() && address.Zone() == ""
}

// unescape decodes the percent escapes and leaves a percent that starts none.
func unescape(text string) string {
	decoded := make([]byte, 0, len(text))
	for index := 0; index < len(text); index++ {
		if text[index] == '%' && index+2 < len(text) {
			if value, err := strconv.ParseUint(text[index+1:index+3], 16, 8); err == nil {
				decoded = append(decoded, byte(value))
				index += 2
				continue
			}
		}
		decoded = append(decoded, text[index])
	}
	return string(decoded)
}

// numbered reports whether the labels name a host: one that ends in a number is
// an IPv4 address or nothing.
func numbered(labels []string) bool {
	if count := len(labels); count > 1 && labels[count-1] == "" {
		labels = labels[:count-1]
	}
	last := labels[len(labels)-1]
	if _, number := part(last); !number && (last == "" || strings.Trim(last, "0123456789") != "") {
		return true
	}
	if len(labels) > 4 {
		return false
	}
	for index, label := range labels {
		limit := uint64(255)
		if index == len(labels)-1 {
			limit = 1<<(8*(5-len(labels))) - 1
		}
		if value, ok := part(label); !ok || value > limit {
			return false
		}
	}
	return true
}

// part reads one part of an IPv4 address: decimal, hexadecimal behind `0x` or
// octal behind a zero. One too large for 64 bits is still a number.
func part(label string) (uint64, bool) {
	base := 10
	switch {
	case label == "0x":
		return 0, true
	case strings.HasPrefix(label, "0x"):
		label, base = label[2:], 16
	case len(label) > 1 && label[0] == '0':
		label, base = label[1:], 8
	}
	// Past 64 bits the conversion answers the largest value.
	value, _ := strconv.ParseUint(label, base, 64)
	return value, label != "" && strings.Trim(label, "0123456789abcdef"[:base]) == ""
}
