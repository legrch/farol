package recovery

import (
	"bytes"
	"errors"
	"io"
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
