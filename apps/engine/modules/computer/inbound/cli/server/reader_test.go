package server

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestLinesAreCutAndThePartialOneIsDropped(t *testing.T) {
	const input = "one\n\ntwo\r\npartial"
	for name, in := range map[string]io.Reader{
		"whole":            strings.NewReader(input),
		"a byte at a time": iotest.OneByteReader(strings.NewReader(input)),
	} {
		r := newReader(in, 100)
		for i, wanted := range []string{"one", "", "two\r"} {
			line, long, err := r.next()
			if string(line) != wanted || long != nil || err != nil {
				t.Fatal(name, i, string(line), long, err)
			}
			if name == "whole" && r.more() != (i < 2) {
				t.Fatal("more", i)
			}
		}
		if _, _, err := r.next(); err != io.EOF {
			t.Fatal(name, err)
		}
	}
}

func TestALineAtTheBoundIsTakenAndALongerOneScanned(t *testing.T) {
	const line = `{"id":7,"x":"0123456789"}`
	for _, cut := range []func(io.Reader) io.Reader{func(r io.Reader) io.Reader { return r }, iotest.OneByteReader} {
		r := newReader(cut(strings.NewReader(line+"\nnext\n")), len(line)+1)
		if got, long, _ := r.next(); string(got) != line || long != nil {
			t.Fatal(string(got), long)
		}
		r = newReader(cut(strings.NewReader(line+"\nnext\n")), len(line))
		got, long, _ := r.next()
		if got != nil || long == nil {
			t.Fatal(string(got), long)
		}
		if id, ok := long.id(); !ok || id != "7" {
			t.Fatal(id, ok)
		}
		if got, _, _ := r.next(); string(got) != "next" {
			t.Fatal(string(got))
		}
	}
}

func TestAScanFindsTheLastIDOfTheTopLevel(t *testing.T) {
	for line, wanted := range map[string]string{
		`{"id":1}`: "1",
		` { "id" : "a}\"b" , "x" : [ {"id":2}, "]" ] } `: `"a}\"b"`,
		`{"id":1,"id":2}`:    "2",
		`{"id":1,"id":null}`: "",
		`{"x":{"id":1}}`:     "",
		`{}`:                 "",
		`{"id":1,"x":{"a":[1,2,{"id":3}],"b":"}"},"y":true}`: "1",
		`{"\u0069d":1}`:     "",
		`{"id":[1]}`:        "",
		`{"id":1.5}`:        "",
		`{"id":01}`:         "",
		`{"id":1}}`:         "",
		`{"id":1} x`:        "",
		`{"id":1,"x"5}`:     "",
		`{"id":1 "x":5}`:    "",
		`[{"id":1}]`:        "",
		`{"id":1,"x":"open`: "",
		`{"id":1]`:          "",
		`{"id":"` + strings.Repeat("a", maximumToken) + `"}`: "",
	} {
		s := &scan{next: '{'}
		s.feed([]byte(line))
		if got, _ := s.id(); got != wanted {
			t.Errorf("%.60s: %q, not %q", line, got, wanted)
		}
	}
}
