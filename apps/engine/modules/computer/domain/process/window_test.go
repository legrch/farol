package process

import (
	"bytes"
	"testing"
)

// A released window takes only the chunks it needs, and is exactly the bytes
// that were held.
func TestReleasedWindowIsCutFromTheChunksItNeeds(t *testing.T) {
	data := make([]byte, 150_000)
	for i := range data {
		data[i] = byte(i / 100)
	}
	digests := ChunkDigests(data)
	total := uint64(len(data))
	for offset, want := range map[uint64]int{
		0:       2,
		1:       3,
		32_767:  3,
		32_768:  2,
		100_000: 2,
		149_999: 1,
		150_000: 0,
	} {
		chunks := WindowChunks("stdout", digests, total, offset)
		if len(chunks) != want {
			t.Fatal("chunks at", offset, len(chunks))
		}
		loaded := make([][]byte, len(chunks))
		for i, chunk := range chunks {
			loaded[i] = data[chunk.Offset : chunk.Offset+uint64(chunk.Bytes)]
		}
		window, held := WindowOf(chunks, loaded, total, offset)
		if !held || window == nil || !bytes.Equal(window, data[offset:min(offset+WindowBytes, total)]) {
			t.Fatal("window at", offset, held, len(window))
		}
	}
}

// Only the published bytes are answered.
func TestReleasedWindowRefusesOtherBytes(t *testing.T) {
	data := bytes.Repeat([]byte("out\n"), OutputChunkBytes/2)
	digests, total := ChunkDigests(data), uint64(len(data))
	chunks := WindowChunks("stdout", digests, total, 0)
	for name, change := range map[string]func([][]byte){
		"other byte": func(loaded [][]byte) { loaded[1][0] = 'O' },
		"short":      func(loaded [][]byte) { loaded[0] = loaded[0][1:] },
		"missing":    func(loaded [][]byte) { loaded[1] = nil },
		"swapped": func(loaded [][]byte) {
			loaded[0], loaded[1] = loaded[1], bytes.Repeat([]byte("err\n"), len(loaded[0])/4)
		},
	} {
		loaded := [][]byte{bytes.Clone(data[:OutputChunkBytes]), bytes.Clone(data[OutputChunkBytes:])}
		change(loaded)
		if _, held := WindowOf(chunks, loaded, total, 0); held {
			t.Error("accepted", name)
		}
	}
}

func TestWindowNamesAPartOutputCanHave(t *testing.T) {
	for _, test := range []struct {
		window      Window
		bounded     bool
		withoutRoof bool
	}{
		{Window{Tail: true}, true, true},
		{Window{
			Tail:         true,
			StdoutOffset: 1,
		}, false, false},
		{Window{StdoutOffset: MaximumOutput}, true, true},
		{Window{StderrOffset: MaximumOutput + 1}, false, true},
		{Window{StdoutOffset: MaximumPosition + 1}, false, false},
	} {
		if test.window.Valid(false) != test.bounded || test.window.Valid(true) != test.withoutRoof {
			t.Error(test.window)
		}
	}
	o := Observation{
		StdoutDropped: 10,
		StdoutBytes:   5,
		StderrBytes:   WindowBytes + 3,
	}
	if got := (Window{
		StdoutOffset: 12,
		StderrOffset: 7,
	}).Relative(o); got != (Window{
		StdoutOffset: 2,
		StderrOffset: 7,
	}) {
		t.Error(got)
	}
	if got := (Window{Tail: true}).Relative(o); got != (Window{StderrOffset: 3}) {
		t.Error(got)
	}
}

// A read without full access names no tail and no byte past the retained ones;
// a tail never names an offset.
func TestWindowAdmitsWhatAReadMayAsk(t *testing.T) {
	for name, test := range map[string]struct {
		window  Window
		bounded bool
		full    bool
	}{
		"start": {Window{}, true, true},
		"last retained": {Window{
			StdoutOffset: MaximumOutput,
			StderrOffset: MaximumOutput,
		}, true, true},
		"stdout past retained": {Window{StdoutOffset: MaximumOutput + 1}, false, true},
		"stderr past retained": {Window{StderrOffset: MaximumOutput + 1}, false, true},
		"tail":                 {Window{Tail: true}, false, true},
		"tail with stdout offset": {Window{
			Tail:         true,
			StdoutOffset: 1,
		}, false, false},
		"tail with stderr offset": {Window{
			Tail:         true,
			StderrOffset: 1,
		}, false, false},
	} {
		if test.window.Admits(false) != test.bounded || test.window.Admits(true) != test.full {
			t.Error(name)
		}
	}
}
