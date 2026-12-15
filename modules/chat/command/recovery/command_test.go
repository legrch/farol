package recovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
)

func TestDecodeIsStrictAndCanonical(t *testing.T) {
	var value port.EmptyRecoveryInput
	if !decode([]byte(`{"OwnerID":"owner"}`), &value) || value.OwnerID != "owner" {
		t.Fatalf("canonical selection refused: %+v", value)
	}
	for _, raw := range []string{``, `{`, `{"ownerID":"owner"}`, `{"Other":1}`, `{"OwnerID":"a","OwnerID":"b"}`, `{} {}`, `[]`, `null`} {
		var v port.EmptyRecoveryInput
		if decode([]byte(raw), &v) {
			t.Errorf("decode(%s) accepted", raw)
		}
	}
	if !selected(port.EmptyRecoveryInput{}) || selected(port.EmptyRecoveryInput{Profile: port.RecoveryProfile{Root: "/p"}}) {
		t.Fatal("a selection must leave its profile to the flags")
	}
}

type shortWriter struct{ n int }

func (w shortWriter) Write(p []byte) (int, error) { return min(w.n, len(p)), nil }

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestLineWritesOneJSONLineOrFails(t *testing.T) {
	var out bytes.Buffer
	if err := line(&out, map[string]int{"a": 1}); err != nil || out.String() != "{\"a\":1}\n" {
		t.Fatalf("line = %q, %v", out.String(), err)
	}
	if err := line(shortWriter{3}, map[string]int{"a": 1}); err != io.ErrShortWrite {
		t.Fatal(err)
	}
	if err := line(failingWriter{}, map[string]int{"a": 1}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if err := line(&out, func() {}); err == nil {
		t.Fatal("unencodable value written")
	}
}

// digest is the JSON array encoding/json writes for a [32]byte.
func digest(d [32]byte) string {
	elements := make([]string, len(d))
	for i, b := range d {
		elements[i] = strconv.Itoa(int(b))
	}
	return "[" + strings.Join(elements, ",") + "]"
}

// malformedDigests are JSON arrays that are not exactly 32 bytes. Before the
// length check, encoding/json decoded the first four as d itself whenever its
// last byte is zero: excess elements are dropped, a missing one is zero and a
// null one is skipped.
func malformedDigests(d [32]byte) map[string]string {
	valid := strings.TrimSuffix(digest(d), "]")
	last := strings.LastIndex(valid, ",")
	return map[string]string{
		"excess 0":     valid + ",0]",
		"excess 255":   valid + ",255]",
		"truncated":    valid[:last] + "]",
		"null element": valid[:last] + ",null]",
		"256":          valid[:last] + ",256]",
		"negative":     valid[:last] + ",-1]",
	}
}

func TestMalformedDigestsAreNot32Bytes(t *testing.T) {
	for name, raw := range malformedDigests([32]byte{7}) {
		var elements []any
		if err := json.Unmarshal([]byte(raw), &elements); err != nil {
			t.Fatal(name, err)
		}
		if n := len(elements); name == "excess 0" || name == "excess 255" {
			if n != 33 {
				t.Fatal(name, n)
			}
		} else if name == "truncated" && n != 31 || name != "truncated" && n != 32 {
			t.Fatal(name, n)
		}
	}
}

// selectionDigests are the digest fields of an empty recovery selection.
var selectionDigests = []string{`{"AccessDigest":%s}`, `{"Selection":{"HeadDigest":%s}}`, `{"Selection":{"LifecycleDigest":%s}}`, `{"Interrupted":{"OriginalHandoffID":"h","ExpectedACKDigest":%s}}`}

// malformedSelections puts each malformed zero digest in each field template.
func malformedSelections(fields []string) map[string]string {
	selections := map[string]string{}
	for _, field := range fields {
		for name, malformed := range malformedDigests([32]byte{}) {
			raw := fmt.Sprintf(field, malformed)
			selections[name+" in "+raw] = raw
		}
	}
	return selections
}
