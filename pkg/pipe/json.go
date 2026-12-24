package pipe

import (
	"encoding/json"
	"io"
)

// Line writes value as one JSON line with one Write call; a short write is
// io.ErrShortWrite, and a value that does not encode writes nothing.
func Line(out io.Writer, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return RawLine(out, encoded)
}

// RawLine writes already encoded bytes and a newline with one Write call; a
// short write is io.ErrShortWrite. It never changes encoded, including its
// spare capacity.
func RawLine(out io.Writer, encoded []byte) error {
	line := append(encoded[:len(encoded):len(encoded)], '\n')
	n, err := out.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	return err
}
