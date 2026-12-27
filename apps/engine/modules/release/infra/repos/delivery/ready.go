//go:build darwin || linux

package delivery

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/trace"
	"golang.org/x/sys/unix"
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
func (r *Repo) OfferNew(root string, value delivery.Ready, expected delivery.Intent) (string, error) {
	if expected.Folder == nil || expected.Folder.Step != delivery.Verifying || expected.Folder.ID != value.ID || !expected.For(value.Manifest) {
		return "", errChanged
	}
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
	if !r.admitted(directory) {
		return "", errChanged
	}
	temporary := readyFile + "." + r.ID()[:24]
	trace.Step("write " + readyFile)
	file, err := r.system.create(at, temporary)
	if err != nil {
		return "", err
	}
	if err = durable.Write(file, data, func() error { return r.system.sync(file) }); err == nil {
		if !sameIntent(at, expected) || !r.admitted(directory) {
			err = errChanged
		} else {
			trace.Step("rename " + readyFile)
			err = publishFresh(at, temporary)
		}
	}
	if err != nil {
		return "", errors.Join(err, r.system.unlink(at, temporary, 0))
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

// Compare the entire record written by Begin, including producer, phase and folder.
func sameIntent(at int, expected delivery.Intent) bool {
	if expected.Folder == nil || expected.Folder.Identity == nil {
		return false
	}
	want, err := encode(intentOf(expected))
	if err != nil {
		return false
	}
	raw, _, err := Read(at, intentFile)
	return err == nil && bytes.Equal(raw, want)
}

// SettleNew runs under the same exclusive claim as publication.
func (r *Repo) SettleNew(root string, expected delivery.Intent, record string, owner repo.DeliveryOwner) error {
	if expected.Folder == nil || expected.Folder.Identity == nil {
		return errChanged
	}
	want, err := encode(intentOf(expected))
	if err != nil {
		return err
	}
	return r.settleRecord(root, digestOf(want), record, owner)
}

// SettlePair retires exactly the bytes admitted on startup, including legacy JSON.
func (r *Repo) SettlePair(root, pending, ready string, owner repo.DeliveryOwner) error {
	// An empty ready digest requires its continued absence after interruption.
	return r.settleRecord(root, pending, ready, owner)
}

func claimed(dir *os.File, owner repo.DeliveryOwner) bool {
	var st unix.Stat_t
	return unix.Fstat(int(dir.Fd()), &st) == nil && owner.Current(&lease.Place{Path: dir.Name(), Device: uint64(st.Dev), Inode: st.Ino})
}

func (r *Repo) settleRecord(root, pending, record string, owner repo.DeliveryOwner) error {
	return r.retireRecord(root, intentFile, pending, owner, func(at int) bool { return r.readyMatches(at, record) })
}

// retireRecord compares the admitted bytes before moving the name and
// verifies the actual displaced file before unlinking it. A paired record
// must remain unchanged across the operation, including the final sync.
func (r *Repo) retireRecord(root, name, digest string, owner repo.DeliveryOwner, paired func(int) bool) error {
	if owner == nil || digest == "" {
		return errChanged
	}
	dir, err := stage.Private(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	at := int(dir.Fd())
	current := func() bool { return claimed(dir, owner) && (paired == nil || paired(at)) }
	raw, _, err := Read(at, name)
	if err != nil || raw == nil || digestOf(raw) != digest || !current() {
		return errChanged
	}
	if err = r.retireWitness(dir, name, digest, current); err != nil {
		return err
	}
	if err = r.system.sync(dir); err != nil {
		return err
	}
	if !r.absentIn(at, name) || !current() {
		return errChanged
	}
	return nil
}

func (r *Repo) settledPair(at int, record string) bool {
	return r.readyMatches(at, record) && r.absentIn(at, intentFile)
}

func (r *Repo) readyMatches(at int, record string) bool {
	raw, _, err := Read(at, readyFile)
	return err == nil && ((record == "" && raw == nil) || (raw != nil && digestOf(raw) == record))
}
