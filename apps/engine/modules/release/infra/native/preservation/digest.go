//go:build darwin || linux

package preservation

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// digest records the private profile-preservation fingerprint in traversal order.
type digest struct{ hash hash.Hash }

func newDigest() *digest {
	h := sha256.New()
	_, _ = h.Write([]byte("farol.closed-profile-preservation/1\x00"))
	return &digest{hash: h}
}

func (d *digest) directory(relative string, mode uint32) error {
	return d.record(relative, "directory", mode, "", false)
}
func (d *digest) file(relative string, mode uint32, sum [32]byte) error {
	return d.record(relative, "file", mode, hex.EncodeToString(sum[:]), true)
}
func (d *digest) link(relative string, mode uint32, target []byte) error {
	return d.record(relative, "symlink", mode, base64.StdEncoding.EncodeToString(target), true)
}
func (d *digest) finish() string { return hex.EncodeToString(d.hash.Sum(nil)) }

func (d *digest) record(relative, kind string, mode uint32, data string, hasData bool) error {
	if !utf8.ValidString(relative) || strings.ContainsRune(relative, '\ufffd') {
		return errInventory
	}
	b := make([]byte, 0, len(relative)+len(data)+40)
	b = append(b, '[')
	b = appendJSString(b, relative)
	b = append(b, ',')
	b = appendJSString(b, kind)
	b = append(b, ',')
	b = strconv.AppendUint(b, uint64(mode&07777), 10)
	b = append(b, ',')
	if hasData {
		b = appendJSString(b, data)
	} else {
		b = append(b, "null"...)
	}
	b = append(b, ']')
	if uint64(len(b)) > uint64(^uint32(0)) {
		return errInventory
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(b)))
	_, _ = d.hash.Write(size[:])
	_, _ = d.hash.Write(b)
	return nil
}

// JSON.stringify emits UTF-8 characters literally, including U+2028 and U+2029.
func appendJSString(b []byte, s string) []byte {
	const digits = "0123456789abcdef"
	b = append(b, '"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b = append(b, '\\', byte(r))
		case '\b':
			b = append(b, '\\', 'b')
		case '\t':
			b = append(b, '\\', 't')
		case '\n':
			b = append(b, '\\', 'n')
		case '\f':
			b = append(b, '\\', 'f')
		case '\r':
			b = append(b, '\\', 'r')
		default:
			if r < 0x20 {
				b = append(b, '\\', 'u', '0', '0', digits[byte(r)>>4], digits[byte(r)&15])
			} else {
				b = utf8.AppendRune(b, r)
			}
		}
	}
	return append(b, '"')
}

// JavaScript's default string sort compares UTF-16 code units, not UTF-8 bytes.
func sortNames(names []string) {
	// The profile can contain 100,000 names. Encode each name once.
	keys := make(map[string][]uint16, len(names))
	for _, name := range names {
		keys[name] = utf16.Encode([]rune(name))
	}
	sort.Slice(names, func(i, j int) bool {
		return slices.Compare(keys[names[i]], keys[names[j]]) < 0
	})
}
