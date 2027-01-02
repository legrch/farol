package conversation

import (
	"strings"
	"testing"
)

// The verdicts are a browser parser's, except the last group.
func TestAuthorityParses(t *testing.T) {
	for address, want := range map[string]bool{
		"https://chatgpt.com/c/12345678": true,
		"HTTPS:chatgpt.com":              true,
		`https:\\chatgpt.com`:            true,
		"https://user:pass@chatgpt.com":  true,
		"https://a@b@chatgpt.com":        true,
		"https://chatgpt.com:":           true,
		"https://chatgpt.com:65535":      true,
		"https://chatgpt.com:000000443":  true,
		"https://chat%67pt.com":          true,
		"https://[::1]:8080/":            true,
		"https://[::ffff:127.0.0.1]":     true,
		"https://127.0.0.1":              true,
		"https://0x7f.1":                 true,
		"https://4294967295":             true,
		"https://a..b":                   true,
		"https://.":                      true,
		"https://a.b.c.d.e":              true,
		"https://1.a":                    true,
		"https://99999999999999999999a":  true,
		"https://a.com\x01":              true,
		"file:x":                         true,
		"file:///x":                      true,
		"file://localhost/x":             true,
		"file://C:/x":                    true,
		"mailto:a b":                     true,
		"foo:/a b":                       true,
		"foo://":                         true,
		"foo://a%zz":                     true,
		`foo://a:1\b`:                    false,

		"https://":                     false,
		"http:":                        false,
		"https:///?x":                  false,
		"https://a b":                  false,
		"https://a<b":                  false,
		"https://a|b":                  false,
		"https://a%zz":                 false,
		"https://a%20b":                false,
		"https://%":                    false,
		"https://user@":                false,
		"https://user@:1":              false,
		"https://:443":                 false,
		"https://chatgpt.com:65536":    false,
		"https://chatgpt.com:-1":       false,
		"https://chatgpt.com:4a":       false,
		"https://[::1":                 false,
		"https://::1]":                 false,
		"https://[chatgpt.com]":        false,
		"https://[1.2.3.4]":            false,
		"https://[fe80::1%25en0]":      false,
		"https://[::1]x":               false,
		"https://256.0.0.1":            false,
		"https://09":                   false,
		"https://1.2.3.4.5":            false,
		"https://4294967296":           false,
		"https://a.1":                  false,
		"https://99999999999999999999": false,
		"wss://a b":                    false,
		"file://a:1/x":                 false,
		"file://a@b/x":                 false,
		"foo://a b":                    false,
		"foo://host:99999":             false,
		"foo://:1":                     false,
		"foo://u@/x":                   false,
		"foo://[x]":                    false,

		// A browser reads these; they are refused here.
		"https://xn--e1afmkfd.xn--p1ai": false,
		"https://пример.рф":             false,
		"https://%C3%A9.com":            false,
	} {
		if got := Parses(address); got != want {
			t.Errorf("%s: %v", strings.ToValidUTF8(address, "?"), got)
		}
	}
}
