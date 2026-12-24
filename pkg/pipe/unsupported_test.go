//go:build !darwin && !linux

package pipe

import (
	"bytes"
	"testing"
)

func TestDeadlineStreamsReturnTheStreamsUnchanged(t *testing.T) {
	in, out := bytes.NewReader([]byte("x")), &bytes.Buffer{}
	r, w, closeStreams, err := DeadlineStreams(in, out)
	if err != nil || r != in || w != out || closeStreams() != nil {
		t.Fatal("streams were not passed through", err)
	}
}
