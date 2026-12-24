package recovery

import (
	"crypto/sha256"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// Digests implements store.PreparedDigests over the persisted spellings of a
// handoff record and of an archive inventory.
type Digests struct{}

func (Digests) RecordDigest(record handoff.Record) ([32]byte, error) {
	raw, err := json.Marshal(record)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

func (Digests) FilesDigest(files map[string]store.RecoveryFile) ([32]byte, error) {
	raw, err := json.Marshal(files)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

var _ store.PreparedDigests = Digests{}
