package journal

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ResultPublication identifies exact durable bytes outside the content-free
// journal. Root is the qualified Chat root, not a request-selected path. The
// digest covers the closed storage version, original binding, result, metadata
// and payload. Zero means memory-only retention and cannot prove restart safety.
// A publication is data, not current read, admission, Send or Follow authority.
type ResultPublication struct {
	Version      uint32
	Root         Root
	StorageRoot  Root
	Digest       [32]byte
	EncodedBytes uint32
}

// Includes at most 8192 payload bytes (base64 encoded) and bounded identity and
// selection evidence. This bounds decoding independently of payload capacity.
const MaxResultRecordBytes = 64 * 1024

// One bound for retained storage and its qualified historical catalogue. No
// silent eviction is permitted when this capacity is reached.
const MaxRetainedResults = turn.MaxRequests

func (p ResultPublication) Valid() bool {
	return p.Version == 1 && p.Root.Device != 0 && p.Root.Inode != 0 &&
		p.StorageRoot.Device == p.Root.Device && p.StorageRoot.Inode != 0 && p.StorageRoot.Inode != p.Root.Inode && p.StorageRoot.OwnerUID == p.Root.OwnerUID &&
		p.Digest != ([32]byte{}) && p.EncodedBytes > 0 && p.EncodedBytes <= MaxResultRecordBytes
}
