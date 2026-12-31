package conversation

import "testing"

func TestAddressKeepsTheTextAndRefusesWhatNoBrowserParses(t *testing.T) {
	for value, want := range map[string]string{
		"":                             "",
		" https://chatgpt.com/c/a ":    "https://chatgpt.com/c/a",
		"https://chat\tgpt.com/\r\n":   "https://chatgpt.com/",
		"HTTPS://CHATGPT.COM:443/c/..": "HTTPS://CHATGPT.COM:443/c/..",
		"https://a.com/ b":             "https://a.com/ b",
		"http://a b@c.com":             "http://a b@c.com",
		"https:a.com":                  "https:a.com",
		"mailto:someone@example.com":   "mailto:someone@example.com",
		"about:blank":                  "about:blank",
		"a+b-c.1:":                     "a+b-c.1:",
		"file://":                      "file://",
		"\x01https://a.com":            "\x01https://a.com",
		"https:////x?y#z":              "https:////x?y#z",
		"https://user:pass@a.com:8/":   "https://user:pass@a.com:8/",
		"http://a.com:":                "http://a.com:",
		"http://a.com:000080":          "http://a.com:000080",
		"wss://a.com:65535":            "wss://a.com:65535",
		"http://[::1]":                 "http://[::1]",
		"http://[1:2::3]:80/x":         "http://[1:2::3]:80/x",
		"http://[::ffff:1.2.3.4]:":     "http://[::ffff:1.2.3.4]:",
		"http://%41.com":               "http://%41.com",
		"http://a_b-c~!$&'()*+,;=.com": "http://a_b-c~!$&'()*+,;=.com",
		"foo://a b:x[":                 "foo://a b:x[",
		// An IPv4 address in each of its spellings, and names that do not end in
		// a number, keep their text.
		"http://1.2.3.4.":                "http://1.2.3.4.",
		"http://0300.0X7f.1":             "http://0300.0X7f.1",
		"http://0x.0x.0":                 "http://0x.0x.0",
		"http://127.1:80":                "http://127.1:80",
		"http://4294967295":              "http://4294967295",
		"http://1.16777215":              "http://1.16777215",
		"http://1.2.65535":               "http://1.2.65535",
		"http://%31%2e1":                 "http://%31%2e1",
		"http://123.foo":                 "http://123.foo",
		"http://a.1x":                    "http://a.1x",
		"http://a.0x1g":                  "http://a.0x1g",
		"http://a.99999999999999999999z": "http://a.99999999999999999999z",
		"http://1..":                     "http://1..",
		"http://.":                       "http://.",
		// Not judged here: the address parser maps a name that is not ASCII first.
		"http://\uff11.1":     "http://\uff11.1",
		"http://a.com/\ufffd": "http://a.com/\ufffd",
		"foo://example.999":   "foo://example.999",
		// Halves that a tab kept apart are one character once it is taken out.
		"a:\xed\xa0\x80\t\xed\xb0\x80.": "a:\U00010000.",
	} {
		if got, ok := tabAddress(value); !ok || got != want {
			t.Errorf("%q: %q %v", value, got, ok)
		}
	}
	for _, value := range []string{
		" ", "/c/0123", "chatgpt.com", "1a:x", ":x", "a b:x", "https:", "http://", "https://:80", "https://user@",
		"https://chat gpt.com/", `ws:\\a b\c`, "ftp://?a", "https://\xff",
		"http://a.com:x", "http://a.com:8a", "http://a.com:-1", "HTTP://a.com:65536",
		"http://a.com:0000000000000000000065536", "http://a:1:2", "http://a<b", "http://a>b", "http://a^b",
		"http://a|b", "http://a[b", "http://a]b", "http://a%b", "http://a%2", "http://a%zz", "http://a%20b",
		"http://a%2fb", "http://a\x01b", "http://a\x7fb", "http://[::1", "http://[]", "http://[g::]",
		"http://[1.2.3.4]", "http://[1::2::3]", "http://[00001::]", "http://[::1.02.3.4]", "http://[fe80::1%eth0]",
		"http://[::1]x", "http://[::1]:x", "http://[::1]:65536",
		"https://example.999/", "http://a.0x1f", "http://a.0x", "http://foo.09", "http://09", "http://256.0.0.1",
		"http://1.256.1", "http://1.2.3.256", "http://1.2.65536", "http://1.16777216", "http://4294967296",
		"http://99999999999999999999999", "http://0xffffffffffffffffffff", "http://1.2.3.4.5", "http://1..2",
		"http://..1", "http://%61.%31", "http://xn--a.999",
		"http://ch\ufffdtgpt.com", "http://a%ef%bf%bd", "http://a%ff", "http://a%ed%a0%80", "http://ch\xed\xa0\x80tgpt.com",
		"a:\xed\xa0\x80\xed\xb0\x80", "a:\xc3\t\xa9",
	} {
		if got, ok := tabAddress(value); ok {
			t.Errorf("%q accepted as %q", value, got)
		}
	}
}
