//go:build darwin || linux

package delivery

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
	"github.com/legrch/farol/pkg/durable"
	"golang.org/x/sys/unix"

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
	data, err := readyBytes(value)
	if err != nil {
		return "", err
	}
	return digestOf(data), r.write(root, readyFile, data)
}

func readyBytes(value delivery.Ready) ([]byte, error) {
	data, err := encode(ready{Schema: "farol.ready-update/1", Handle: value.Handle, Manifest: value.Manifest, Notes: value.Notes, ID: value.ID})
	if err == nil {
		_, err = codec.DecodeRetained(data)
	}
	return data, err
}

// OfferNew never replaces a prior offer, even one that appeared during sync.
// Losing confirmation after publication keeps the download for recovery.
func (r *Repo) OfferNew(root string, value delivery.Ready) (string, error) {
	data, err := readyBytes(value)
	if err != nil {
		return "", err
	}
	directory, err := stage.Private(root)
	if err != nil {
		return "", err
	}
	defer func() { _ = directory.Close() }()
	at := int(directory.Fd())
	temporary := readyFile + "." + r.ID()[:24]
	file, err := r.system.create(at, temporary)
	if err != nil {
		return "", err
	}
	if err = durable.Write(file, data, func() error { return r.system.sync(file) }); err == nil {
		err = unix.Linkat(at, temporary, at, readyFile, 0)
	}
	if err = errors.Join(err, r.system.unlink(at, temporary, 0)); err != nil {
		return "", err
	}
	if err = r.system.sync(directory); err != nil {
		return "", err
	}
	digest := digestOf(data)
	got, _, err := Read(at, readyFile)
	if err != nil || digestOf(got) != digest {
		return "", errChanged
	}
	return digest, nil
}

// Offered is whether there may be such a record.
func (r *Repo) Offered(root string) bool { return !r.absent(root, readyFile) }
