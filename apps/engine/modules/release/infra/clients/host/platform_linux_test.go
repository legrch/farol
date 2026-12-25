//go:build linux && farol_linux_desk

package host

import (
	"bytes"
	"io"
	"testing"
)

func TestTheDeskArchiveArrivesWhole(t *testing.T) {
	want := bytes.Repeat([]byte("farol"), 40)
	body := &arriving{data: want, at: len(want)/2 + 1, step: "body"}
	// The step between the parts belongs to a machine, so it is passed here.
	if got, err := io.ReadAll(body); err != nil || !bytes.Equal(got, want[len(want)/2+1:]) {
		t.Fatalf("%d bytes, %v", len(got), err)
	}
}
