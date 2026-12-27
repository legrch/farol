//go:build darwin || linux

package delivery

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"github.com/legrch/farol/pkg/trace"
)

const retirementPrefix = ".retiring-record-"

// retirementOrigins are the only names that a record is retired from, by the word
// for each in its private name.
var retirementOrigins = map[string]string{
	"download-pending":     intentFile,
	"ready-exchange":       exchangeFile,
	"retiring-interrupted": retiringInterrupted,
	"ready":                readyFile,
	"restore-pending":      restoreFile,
}

var retirementForm = regexp.MustCompile(`^\.retiring-record-([a-z-]+)-[0-9a-f]{32}$`)

// retirementName is a fresh private name that says where its record came from. It
// is empty for a name that no record is retired from.
func (r *Repo) retirementName(origin string) string {
	for word, name := range retirementOrigins {
		if name == origin {
			return retirementPrefix + word + "-" + r.ID()
		}
	}
	return ""
}

// retiredFrom is the protocol name in a private one. Older releases named none, and
// such a record stays where it is.
func retiredFrom(private string) (string, bool) {
	parts := retirementForm.FindStringSubmatch(private)
	if parts == nil {
		return "", false
	}
	origin, ok := retirementOrigins[parts[1]]
	return origin, ok
}

// leftovers are the names that a retirement or an exchange has only while it runs.
func leftovers(directory *os.File) ([]string, error) {
	if _, err := directory.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	names, err := directory.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, name := range names {
		if name == exchangeFile || name == retiringInterrupted || strings.HasPrefix(name, retirementPrefix) {
			found = append(found, name)
		}
	}
	return found, nil
}

// fenced is whether a step on a record may have been cut off. It is never inferred
// to be a completed one.
func (r *Repo) fenced(directory *os.File) bool {
	at := int(directory.Fd())
	found, err := leftovers(directory)
	return err != nil || len(found) > 0 || !r.absentIn(at, exchangeFile) || !r.absentIn(at, retiringInterrupted)
}

// Recover claims the folder as Claim does, and first puts back the record that an
// ended process was retiring. The lock proves that it ended. A cancelled caller, or
// one that began in another folder, changes nothing.
func (r *Repo) Recover(ctx context.Context, root string, started *lease.Place) (repo.DeliveryOwner, error) {
	held, err := lock(root)
	if err != nil {
		return nil, err
	}
	current := func() bool { return ctx.Err() == nil && held.Current(started) }
	if !current() {
		err = errChanged
	} else if err = r.putBack(root, held.updates, current); err == nil && (!current() || r.fenced(held.updates)) {
		err = errChanged
	}
	if err != nil {
		held.Release()
		return nil, err
	}
	return held, nil
}

// putBack restores what was there before the step that was cut off, for the ordinary
// settlement to decide again. One step leaves one name, so several are not the work of
// one process and none of them is touched. Every state on the way is one that the
// next start puts back in the same manner.
func (r *Repo) putBack(root string, directory *os.File, current func() bool) error {
	found, err := leftovers(directory)
	if err != nil || len(found) == 0 {
		return err
	}
	if len(found) > 1 {
		return errChanged
	}
	at, name, origin := int(directory.Fd()), found[0], found[0]
	private := strings.HasPrefix(name, retirementPrefix)
	if private {
		var known bool
		if origin, known = retiredFrom(name); !known {
			return errChanged
		}
	}
	data, _, err := Read(at, name)
	if err != nil || data == nil {
		return errors.Join(errChanged, err)
	}
	// All of it is judged before any of it moves.
	var ready, pending string
	switch origin {
	case exchangeFile:
		var ok bool
		if ready, pending, ok = r.cutExchange(at, root, data); !ok {
			return errChanged
		}
	case readyFile, restoreFile:
		if origin == readyFile {
			_, err = codec.DecodeRetained(data)
		} else {
			_, err = codec.DecodeRestore(data)
		}
		if err != nil || !r.absentIn(at, origin) {
			return errors.Join(errChanged, err)
		}
	case retiringInterrupted:
		if _, err := codec.DecodeDownload(data); err != nil {
			return errors.Join(errChanged, err)
		}
		fallthrough
	default:
		if !r.absentIn(at, intentFile) {
			return errChanged
		}
	}
	digest := digestOf(data)
	if private {
		if err := r.restore(directory, name, origin, digest, current); err != nil {
			return err
		}
	}
	switch origin {
	case retiringInterrupted:
		return r.restore(directory, retiringInterrupted, intentFile, digest, current)
	case exchangeFile:
		same := func() bool {
			raw, _, err := Read(at, intentFile)
			return err == nil && raw != nil && digestOf(raw) == pending && r.readyMatches(at, ready) && current()
		}
		if err := r.retireWitness(directory, exchangeFile, digest, same); err != nil {
			return err
		}
		return r.system.sync(directory)
	}
	return nil
}

// restore moves a record to a name that nothing has.
func (r *Repo) restore(directory *os.File, from, to, digest string, current func() bool) error {
	if !current() {
		return errChanged
	}
	at := int(directory.Fd())
	trace.Step("restore " + to)
	if err := r.system.exclusive(at, from, to); err != nil {
		return err
	}
	if data, _, err := Read(at, to); err != nil || data == nil || digestOf(data) != digest {
		// Another file had taken the private name.
		return errors.Join(errChanged, err, r.system.exclusive(at, to, from), r.system.sync(directory))
	}
	return r.system.sync(directory)
}

// cutExchange admits the two states of an exchange that was cut off: the exchange
// name has the new record and the old one is still offered, or the other way round.
// It answers with the digests of the records that must not change meanwhile.
func (r *Repo) cutExchange(at int, root string, displaced []byte) (ready, pending string, ok bool) {
	raw, _, err := Read(at, intentFile)
	if err != nil || raw == nil {
		return "", "", false
	}
	offered, _, err := Read(at, readyFile)
	if err != nil || offered == nil {
		return "", "", false
	}
	intent, err := codec.DecodeDownload(raw)
	if err != nil || intent.Download == nil || intent.Download.Phase != string(delivery.Verifying) {
		return "", "", false
	}
	isNew := func(data []byte) bool {
		_, _, ok := localArchive(data, intent, filepath.Join(root, delivery.FolderPrefix+intent.Download.ID))
		return ok
	}
	isOld := func(data []byte) bool {
		id, ok := replaceable(data, root)
		return ok && id != intent.Download.ID
	}
	// The surviving offer must be one that a start admits, whichever it is.
	exchanged := func(before, after []byte) bool {
		_, _, ok := replacementSource(before, after)
		return ok && isOld(before) && isNew(after)
	}
	ok = exchanged(offered, displaced) || exchanged(displaced, offered)
	return digestOf(offered), digestOf(raw), ok
}
