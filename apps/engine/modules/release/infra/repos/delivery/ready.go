//go:build darwin || linux

package delivery

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
)

const readyFile = "ready.json"

// ready is the record of an update that waits for the owner. The desktop adds to
// it from the restart on.
type ready struct {
	Schema    string             `json:"schema"`
	Handle    string             `json:"handle"`
	Manifest  selection.Manifest `json:"manifest"`
	Notes     string             `json:"notes,omitempty"`
	Operation *struct{}          `json:"operation"`
	ID        string             `json:"downloadId"`
}

// digestOf names the exact content of a record.
func digestOf(data []byte) string {
	is := sha256.Sum256(data)
	return hex.EncodeToString(is[:])
}

// Offer writes the record. One that could not be read back is not written.
func (r *Repo) Offer(root string, value delivery.Ready) (string, error) {
	data, err := encode(ready{Schema: "farol.ready-update/1", Handle: value.Handle, Manifest: value.Manifest, Notes: value.Notes, ID: value.ID})
	if err == nil {
		_, err = codec.DecodeRetained(data)
	}
	if err != nil {
		return "", err
	}
	return digestOf(data), r.write(root, readyFile, data)
}

// Offered is whether there may be such a record.
func (r *Repo) Offered(root string) bool { return !r.absent(root, readyFile) }
