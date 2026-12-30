package process

import "crypto/sha256"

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
		out = append(out, OutputChunk{Stream: stream, Offset: at, Bytes: uint32(min(OutputChunkBytes, total-at)),
			SHA256: digests[at/OutputChunkBytes]})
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
