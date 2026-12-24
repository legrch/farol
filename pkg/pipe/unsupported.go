//go:build !darwin && !linux

package pipe

import "io"

// DeadlineStreams returns the streams unchanged where no native duplication
// is qualified.
func DeadlineStreams(in io.Reader, out io.Writer) (io.Reader, io.Writer, func() error, error) {
	return in, out, func() error { return nil }, nil
}
