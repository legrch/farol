package cli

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
	encoded = append(encoded, '\n')
	n, err := out.Write(encoded)
	if err == nil && n != len(encoded) {
		err = io.ErrShortWrite
	}
	return err
}
