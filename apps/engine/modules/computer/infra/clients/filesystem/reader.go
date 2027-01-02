package filesystem

import (
	"io"
	"unicode/utf8"
)

// lineReader reads one long line to the matcher. A match over bytes runs to its
// end whatever time it takes; a match over a reader ends where the reader does.
type lineReader struct {
	line  []byte
	runes int
	check func() error
	err   error
}

func (r *lineReader) ReadRune() (rune, int, error) {
	if len(r.line) == 0 || r.err != nil {
		return 0, 0, io.EOF
	}
	if r.runes++; r.runes%searchCheckRunes == 0 {
		if r.err = r.check(); r.err != nil {
			return 0, 0, io.EOF
		}
	}
	// A byte that is no UTF-8 reads as the matcher reads it in a slice.
	value, size := utf8.DecodeRune(r.line)
	r.line = r.line[size:]
	return value, size, nil
}

// match is where the expression first matches line, as FindIndex says it.
func (s *searchScan) match(line []byte) ([]int, error) {
	// A plain literal is looked for in the time it takes to read the line.
	if _, literal := s.expression.LiteralPrefix(); literal || len(line) <= searchLongLine {
		return s.expression.FindIndex(line), nil
	}
	reader := &lineReader{
		line: line,
		check: func() error {
			if err := s.checkpoint(); err != nil || !s.stop {
				return err
			}
			return io.EOF
		},
	}
	location := s.expression.FindReaderIndex(reader)
	// What matched in a line that was cut short is no match of the line. At the
	// deadline the line is a gap, and what was found before it stays.
	if reader.err == nil {
		return location, nil
	}
	if s.stop && reader.err == io.EOF {
		return nil, nil
	}
	return nil, reader.err
}
