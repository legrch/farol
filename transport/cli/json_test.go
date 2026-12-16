package cli

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type codecWriter struct {
	writes int
	n      int
	err    error
}

func (w *codecWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.err != nil {
		return 0, w.err
	}
	return min(w.n, len(p)), nil
}

func TestLineWritesOneJSONLineOrFails(t *testing.T) {
	var out bytes.Buffer
	if err := Line(&out, map[string]int{"a": 1}); err != nil || out.String() != "{\"a\":1}\n" {
		t.Fatalf("Line = %q, %v", out.String(), err)
	}
	short := &codecWriter{n: 3}
	if err := Line(short, map[string]int{"a": 1}); err != io.ErrShortWrite || short.writes != 1 {
		t.Fatal(err, short.writes)
	}
	vanished := &codecWriter{err: io.ErrClosedPipe}
	if err := Line(vanished, map[string]int{"a": 1}); !errors.Is(err, io.ErrClosedPipe) || vanished.writes != 1 {
		t.Fatal(err)
	}
	unencodable := &codecWriter{}
	if err := Line(unencodable, func() {}); err == nil || unencodable.writes != 0 {
		t.Fatal("unencodable value written")
	}
}
