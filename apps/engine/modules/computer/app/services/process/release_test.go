package process

import (
	"bytes"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// A released window takes only the chunks it needs, and is exactly the bytes
// that were held.
func TestReleasedWindowIsCutFromTheChunksItNeeds(t *testing.T) {
	data := make([]byte, 150_000)
	for i := range data {
		data[i] = byte(i / 100)
	}
	digests := chunkDigests(data)
	total := uint64(len(data))
	for offset, want := range map[uint64]int{0: 2, 1: 3, 32_767: 3, 32_768: 2, 100_000: 2, 149_999: 1, 150_000: 0} {
		chunks := windowChunks("stdout", digests, total, offset)
		if len(chunks) != want {
			t.Fatal("chunks at", offset, len(chunks))
		}
		loaded := make([][]byte, len(chunks))
		for i, chunk := range chunks {
			loaded[i] = data[chunk.Offset : chunk.Offset+uint64(chunk.Bytes)]
		}
		window, held := windowOf(chunks, loaded, total, offset)
		if !held || window == nil || !bytes.Equal(window, data[offset:min(offset+WindowBytes, total)]) {
			t.Fatal("window at", offset, held, len(window))
		}
	}
}

// Only the published bytes are answered.
func TestReleasedWindowRefusesOtherBytes(t *testing.T) {
	data := bytes.Repeat([]byte("out\n"), processdomain.OutputChunkBytes/2)
	digests, total := chunkDigests(data), uint64(len(data))
	chunks := windowChunks("stdout", digests, total, 0)
	for name, change := range map[string]func([][]byte){
		"other byte": func(loaded [][]byte) { loaded[1][0] = 'O' },
		"short":      func(loaded [][]byte) { loaded[0] = loaded[0][1:] },
		"missing":    func(loaded [][]byte) { loaded[1] = nil },
		"swapped": func(loaded [][]byte) {
			loaded[0], loaded[1] = loaded[1], bytes.Repeat([]byte("err\n"), len(loaded[0])/4)
		},
	} {
		loaded := [][]byte{bytes.Clone(data[:processdomain.OutputChunkBytes]), bytes.Clone(data[processdomain.OutputChunkBytes:])}
		change(loaded)
		if _, held := windowOf(chunks, loaded, total, 0); held {
			t.Error("accepted", name)
		}
	}
}
