//go:build darwin || linux

package delivery

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
)

const (
	intentFile      = "download-pending.json"
	interruptedFile = "last-interrupted-download.json"
	fenceFile       = "package-cleanup-pending.json"
)

type producer struct {
	PID   int64  `json:"pid"`
	Start string `json:"processStart"`
}

type identity struct {
	Device string `json:"dev"`
	Inode  string `json:"ino"`
	Birth  string `json:"birthtimeNs"`
}

type download struct {
	Step     delivery.Step `json:"phase,omitempty"`
	ID       string        `json:"id"`
	Producer producer      `json:"producer"`
	Identity *identity     `json:"identity,omitempty"`
}

type intent struct {
	Schema        string    `json:"schema"`
	BuildID       string    `json:"buildId"`
	ArchiveSHA256 string    `json:"archiveSha256"`
	Download      *download `json:"download,omitempty"`
}

func intentOf(value delivery.Intent) intent {
	out := intent{Schema: "farol.update-download-intent/1", BuildID: value.BuildID, ArchiveSHA256: value.ArchiveSHA256}
	if f := value.Folder; f != nil {
		out.Download = &download{Step: f.Step, ID: f.ID, Producer: producer(f.Producer), Identity: (*identity)(f.Identity)}
	}
	return out
}

// encode is a record as the desktop writes it: one line of JSON.
func encode(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(value)
	return separators.ReplaceAllFunc(out.Bytes(), func(escape []byte) []byte {
		switch string(escape) {
		case `\u2028`:
			return []byte("\u2028")
		case `\u2029`:
			return []byte("\u2029")
		}
		return escape
	}), err
}

// separators finds every escape, so that a backslash is never taken for the start
// of one. Go escapes the two line separators of Unicode, and JavaScript does not.
var separators = regexp.MustCompile(`\\(?:u[0-9a-f]{4}|.)`)

// Pending is the record of the download that began.
func (r *Repo) Pending(root string) (*delivery.Intent, error) {
	value, _, err := r.PendingRecord(root)
	return value, err
}

func (r *Repo) PendingRecord(root string) (*delivery.Intent, string, error) {
	data, written, err := r.find(root, intentFile)
	if err != nil || data == nil {
		return nil, "", err
	}
	record, err := codec.DecodeDownload(data)
	if err != nil {
		return nil, "", err
	}
	out := &delivery.Intent{BuildID: record.BuildID, ArchiveSHA256: record.ArchiveSHA256, Written: written.UnixMilli()}
	if d := record.Download; d != nil {
		if d.Producer.ProcessStart == nil {
			return nil, "", codec.Invalid
		}
		out.Folder = &delivery.Folder{Step: delivery.Step(d.Phase), ID: d.ID, Producer: delivery.Producer{PID: d.Producer.PID, Start: *d.Producer.ProcessStart}}
		if d.Device != "" {
			out.Folder.Identity = &delivery.Identity{Device: d.Device, Inode: d.Inode, Birth: d.BirthtimeNS}
		}
	}
	return out, digestOf(data), nil
}

// Begin writes that record. One that could not be read back is not written.
func (r *Repo) Begin(root string, value delivery.Intent) error {
	data, err := encode(intentOf(value))
	if err != nil {
		return err
	}
	if _, err := codec.DecodeDownload(data); err != nil {
		return err
	}
	return r.write(root, intentFile, data)
}

// Settle removes that record.
func (r *Repo) Settle(root string) error { return r.remove(root, intentFile) }

func (r *Repo) guarded(owner repo.DeliveryOwner, pending, ready string) *Repo {
	copy := *r
	copy.guard = func(dir *os.File) bool {
		if owner == nil || pending == "" {
			return false
		}
		at := int(dir.Fd())
		raw, _, err := Read(at, intentFile)
		return err == nil && raw != nil && digestOf(raw) == pending && r.readyMatches(at, ready) && claimed(dir, owner)
	}
	return &copy
}

func (r *Repo) GuardFolders(owner repo.DeliveryOwner, pending, ready string) repo.PendingFolders {
	return r.guarded(owner, pending, ready)
}

func (r *Repo) InterruptPending(root string, value delivery.Intent, at int64, owner repo.DeliveryOwner, pending, ready string) error {
	return r.guarded(owner, pending, ready).Interrupt(root, value, at)
}

// Interrupt keeps the last record whose folder was removed.
func (r *Repo) Interrupt(root string, value delivery.Intent, at int64) error {
	data, err := encode(struct {
		Schema   string `json:"schema"`
		Intent   intent `json:"intent"`
		Outcome  string `json:"outcome"`
		Observed string `json:"observedAt"`
	}{"farol.interrupted-download/1", intentOf(value), "producer-ended-stage-removed", time.UnixMilli(at).UTC().Format(instantForm)})
	if err != nil {
		return err
	}
	return r.write(root, interruptedFile, data)
}

// FenceOwned refuses to publish a stale extraction handle into a successor profile.
func (r *Repo) FenceOwned(root, handle string, owner repo.DeliveryOwner) error {
	scoped := *r
	scoped.guard = func(dir *os.File) bool { return owner != nil && claimed(dir, owner) }
	if owner == nil || !owner.Current(nil) {
		return errChanged
	}
	return scoped.Fence(root, handle)
}

// Fence says that the package of an archive is still unpacked.
func (r *Repo) Fence(root, handle string) error {
	if !r.absent(root, fenceFile) {
		return nil
	}
	data, err := encode(struct {
		Schema string `json:"schema"`
		Handle string `json:"handle"`
	}{"farol.update-package-cleanup/1", handle})
	if err != nil {
		return err
	}
	return r.publish(root, fenceFile, data, "", true)
}

func (r *Repo) ForOwner(owner repo.DeliveryOwner) repo.FreshOffers {
	scoped := *r
	scoped.guard = func(dir *os.File) bool {
		return owner != nil && claimed(dir, owner) && r.readyMatches(int(dir.Fd()), "")
	}
	return &scoped
}

// ReserveNew advances an import only from its own preceding durable state.
func (r *Repo) ReserveNew(root string, next delivery.Intent) error {
	if next.Folder == nil {
		return errChanged
	}
	data, err := encode(intentOf(next))
	if err != nil {
		return err
	}
	if _, err := codec.DecodeDownload(data); err != nil {
		return err
	}
	before := *next.Folder
	switch {
	case before.Step == delivery.Downloading && before.Identity == nil:
		return r.publish(root, intentFile, data, "", true)
	case before.Step == delivery.Downloading:
		before.Identity = nil
	case before.Step == delivery.Verifying && before.Identity != nil:
		before.Step = delivery.Downloading
	default:
		return errChanged
	}
	prior := next
	prior.Folder = &before
	raw, err := encode(intentOf(prior))
	if err != nil {
		return err
	}
	return r.writeOver(root, intentFile, data, digestOf(raw))
}

func (r *Repo) OwnsNew(root string, expected delivery.Intent) bool {
	return r.OwnedDigest(root, expected) != ""
}

// OwnedDigest binds authorization and the returned digest to one read.
func (r *Repo) OwnedDigest(root string, expected delivery.Intent) string {
	data, _, err := r.read(root, intentFile)
	want, encoded := encode(intentOf(expected))
	if err != nil || encoded != nil || !bytes.Equal(data, want) || r.Offered(root) {
		return ""
	}
	return digestOf(data)
}
