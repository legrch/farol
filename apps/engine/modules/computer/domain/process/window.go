package process

import "crypto/sha256"

// Window is the part of a command's two outputs that one read asks for.
type Window struct {
	StdoutOffset uint64
	StderrOffset uint64
	Tail         bool
}

// Valid reports that the window asks for a part that output can have. A tail
// names no offset, and only a command with full access reads past the retained
// bytes.
func (w Window) Valid(full bool) bool {
	if w.Tail {
		return w.StdoutOffset == 0 && w.StderrOffset == 0
	}
	if full {
		return max(w.StdoutOffset, w.StderrOffset) <= MaximumPosition
	}
	return max(w.StdoutOffset, w.StderrOffset) <= MaximumOutput
}

// Admits reports that a read may ask for this window: without full access no
// offset lies past the retained bytes and no tail is asked, and a tail names no
// offset.
func (w Window) Admits(full bool) bool {
	if !full && (max(w.StdoutOffset, w.StderrOffset) > MaximumOutput || w.Tail) {
		return false
	}
	return !w.Tail || w.StdoutOffset == 0 && w.StderrOffset == 0
}

// Relative is the window in the positions of the bytes the observation retains.
func (w Window) Relative(o Observation) Window {
	return Window{
		StdoutOffset: Position(w.StdoutOffset, o.StdoutDropped, o.StdoutBytes, w.Tail),
		StderrOffset: Position(w.StderrOffset, o.StderrDropped, o.StderrBytes, w.Tail),
	}
}

// ChunkDigests are the digests of the chunks a stream is stored in.
func ChunkDigests(data []byte) [][32]byte {
	var out [][32]byte
	for at := 0; at < len(data); at += OutputChunkBytes {
		out = append(out, sha256.Sum256(data[at:min(at+OutputChunkBytes, len(data))]))
	}
	return out
}

// WindowChunks names the chunks that hold the window of one stream at offset.
func WindowChunks(stream string, digests [][32]byte, total, offset uint64) []OutputChunk {
	if offset >= total {
		return nil
	}
	var out []OutputChunk
	for at := offset - offset%OutputChunkBytes; at < min(offset+WindowBytes, total); at += OutputChunkBytes {
		out = append(out, OutputChunk{
			Stream: stream,
			Offset: at,
			Bytes:  uint32(min(OutputChunkBytes, total-at)),
			SHA256: digests[at/OutputChunkBytes],
		})
	}
	return out
}

// WindowOf cuts the window at offset out of the loaded chunks, and reports
// whether they are the published ones.
func WindowOf(chunks []OutputChunk, loaded [][]byte, total, offset uint64) ([]byte, bool) {
	var joined []byte
	for i, chunk := range chunks {
		if len(loaded[i]) != int(chunk.Bytes) || sha256.Sum256(loaded[i]) != chunk.SHA256 {
			return nil, false
		}
		joined = append(joined, loaded[i]...)
	}
	if len(chunks) == 0 {
		return []byte{}, true
	}
	return joined[offset-chunks[0].Offset : min(offset+WindowBytes, total)-chunks[0].Offset], true
}
