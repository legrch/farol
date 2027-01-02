package server

import (
	"bytes"
	"encoding/json"
	"io"
)

// maximumLine bounds one line of input with its newline. 10 MiB is far above
// any request a tool takes.
const maximumLine = 10 << 20

// reader takes whole lines from a stream. What a stream ends with is no line.
type reader struct {
	in    io.Reader
	bound int
	chunk []byte
	rest  []byte // read and not yet taken
}

func newReader(in io.Reader, bound int) *reader {
	return &reader{
		in:    in,
		bound: bound,
		chunk: make([]byte, 64<<10),
	}
}

// next is the next line without its newline. A longer one than the bound is
// dropped whole and comes as its scan, which may still tell its request ID.
func (r *reader) next() (line []byte, long *scan, err error) {
	size := 0
	for {
		if len(r.rest) == 0 {
			n, err := r.in.Read(r.chunk)
			if n == 0 {
				if err != nil {
					return nil, nil, err
				}
				continue
			}
			r.rest = r.chunk[:n]
		}
		part, _, whole := bytes.Cut(r.rest, []byte{'\n'})
		if whole {
			part = r.rest[:len(part)+1]
		}
		r.rest = r.rest[len(part):]
		size += len(part)
		if size > r.bound && long == nil {
			long = &scan{next: '{'}
			long.feed(line)
			line = nil
		}
		if long != nil {
			long.feed(part)
		} else {
			line = append(line, part...)
		}
		switch {
		case whole && long != nil:
			return nil, long, nil
		case whole:
			return line[:len(line)-1], nil, nil
		}
	}
}

// more reports that another whole line is here already.
func (r *reader) more() bool {
	return bytes.IndexByte(r.rest, '\n') >= 0
}

// maximumToken bounds the names and the ID that a scan holds.
const maximumToken = 256

// scan finds the ID of a request too large to hold, a byte at a time. The last
// ID at the top level stands, as in a parsed object; an ID deeper is none.
type scan struct {
	depth   int
	quoted  bool
	escaped bool
	invalid bool
	// next is what may follow at the top level: '{' the object, 'k' a name,
	// ':', 'v' a value, ',' and 'e' nothing.
	next byte
	held []byte
	name string
	last []byte
}

func (s *scan) feed(part []byte) {
	for _, letter := range part {
		if s.invalid {
			return
		}
		s.read(letter)
	}
}

func (s *scan) hold(letter byte) {
	if len(s.held) <= maximumToken {
		s.held = append(s.held, letter)
	}
}

// valued ends a value of the top level.
func (s *scan) valued() {
	if s.name == `"id"` {
		s.last = nil
		if len(s.held) <= maximumToken {
			s.last = bytes.Clone(s.held)
		}
	}
	s.held, s.next = s.held[:0], ','
}

func (s *scan) read(letter byte) {
	if s.quoted {
		s.string(letter)
		return
	}
	top, value := s.depth == 1, s.next == 'v'
	scalar := top && value && len(s.held) > 0
	switch letter {
	case ' ', '\t', '\r', '\n':
		if scalar {
			s.valued()
		}
		return
	case ',', '}':
		if scalar {
			s.valued()
		}
	}
	// A string, an object or an array starts where nothing was held yet.
	starts := value && len(s.held) == 0
	switch letter {
	case '"':
		s.quoted = true
		s.invalid = s.depth == 0 || top && s.next != 'k' && !starts
		if top {
			s.hold(letter)
		}
	case '{', '[':
		switch {
		case s.depth == 0:
			s.invalid = letter != '{' || s.next != '{'
			s.next = 'k'
		case top:
			s.invalid = !starts
		}
		s.depth++
	case '}', ']':
		s.depth--
		switch s.depth {
		case 1:
			s.valued()
		case 0:
			s.invalid = letter != '}' || s.next != ',' && s.next != 'k'
			s.next = 'e'
		case -1:
			s.invalid = true
		}
	default:
		switch {
		case s.depth > 1:
		case top && letter == ':' && s.next == ':':
			s.next = 'v'
		case top && letter == ',' && s.next == ',':
			s.next = 'k'
		case top && s.next == 'v':
			s.hold(letter)
		default:
			s.invalid = true
		}
	}
}

func (s *scan) string(letter byte) {
	if s.depth == 1 {
		s.hold(letter)
	}
	switch {
	case s.escaped:
		s.escaped = false
	case letter == '\\':
		s.escaped = true
	case letter == '"':
		s.quoted = false
		if s.depth != 1 {
			return
		}
		if s.next == 'v' {
			s.valued()
			return
		}
		s.name = string(s.held)
		s.held, s.next = s.held[:0], ':'
	}
}

// id is the ID of the whole line, false where the line or the ID is not well
// formed.
func (s *scan) id() (string, bool) {
	if s.invalid || s.next != 'e' || !json.Valid(s.last) {
		return "", false
	}
	return identity(s.last)
}
