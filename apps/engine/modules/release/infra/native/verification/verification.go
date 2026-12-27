//go:build unix

// Package verification unpacks a kept archive with the reviewed extractor, has the
// bundle measured by the content verifier, and cleans up what ended processes
// left. Both tools stay processes of their own, as they are for the desktop: a
// crash in one of them, a hang or an archive made to exhaust memory ends there,
// and can be ended from here. The folder, the names in it and its lease are those
// of the desktop, so that each side can clean up after the other.
package verification

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
)

const (
	// extractorDigest is the reviewed extractor as it is built. Its name on disk is
	// that of the script it replaced, which packages still carry.
	extractorDigest   = "1e8dcf65b154252491c2329e4bf293a562426ffbc25ecee97b2c0f6444eb1beb"
	extractorCopy     = ".update_archive.py"
	maxExtractorBytes = 8 * 1024 * 1024

	childLimit = 10 * time.Minute
	// childGrace is how long a killed child may take to be gone.
	childGrace = 10 * time.Second

	// A process that ended may leave one extraction behind; the folder never
	// holds more of them, nor more entries.
	maxExtractions = 1
	maxEntries     = 1024
)

// Tools are the executables that a package is judged with. They come from the
// running installation, never from the package.
type Tools struct {
	Extractor, Verifier, Node string
	// Recheck says that they are still what they were when they were admitted.
	Recheck func(context.Context) error
	// Pin is the digest of the extractor in a signed installation, where signing
	// changed it. It is asked after Recheck. Without it the reviewed one counts.
	Pin func() (string, error)
}

// Extractions unpacks archives.
type Extractions struct {
	archives     *stage.Stage
	tools        func(context.Context) (Tools, error)
	digest       string
	limit, grace time.Duration
	own          int64
	zone         func() ([]byte, error)
	now          func() time.Time
	observe      func(context.Context, int64) (client.ProcessObservation, error)
	discovered   func(parent string)
	system       system
}

// system is the steps that a test can make fail.
type system struct {
	write  func(*os.File, []byte) (int, error)
	free   func(string) (int64, error)
	list   func(*os.File, int) ([]string, error)
	remove func(*os.Root, string) error
	rmdir  func(*os.Root, string) error
	sync   func(*os.File) error
}

var _ client.PackageStage = (*Extractions)(nil)

// New unpacks archives of that stage. tools admits the tools for one package; its
// refusal ends the verification, and nothing else is tried in their place.
func New(archives *stage.Stage, tools func(context.Context) (Tools, error)) *Extractions {
	return &Extractions{
		archives: archives, tools: tools, digest: extractorPin(), limit: childLimit, grace: childGrace,
		own: int64(os.Getpid()), zone: systemZone, now: time.Now, observe: observe, discovered: func(string) {},
		system: system{
			write: (*os.File).Write, free: free, list: (*os.File).Readdirnames,
			remove: (*os.Root).RemoveAll, rmdir: (*os.Root).Remove, sync: (*os.File).Sync,
		},
	}
}

func full(err error) bool { return errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) }

// refusal is why a step with a context did not succeed. What is unknown stays so;
// otherwise a caller that gave up is the reason of whatever failed, and says
// nothing about the package.
func refusal(ctx context.Context, err error) error {
	var failure *download.Failure
	switch {
	case errors.Is(err, errLoose):
		return download.Uncertain(download.ReasonCleanup)
	case errors.As(err, &failure) && failure.Unknown:
		return failure
	case ctx.Err() != nil:
		return download.Refuse(selection.Interrupted, download.ReasonCancelled)
	}
	return rejection(err)
}

// rejection is why this package is not taken: the disk, or the package.
func rejection(err error) error {
	var failure *download.Failure
	switch {
	case errors.As(err, &failure):
		return failure
	case full(err):
		return download.Refuse(selection.DiskFull, download.ReasonDisk)
	}
	return download.Refuse(selection.PackageMismatch, download.ReasonVerify)
}

// extraction is one folder, and the archive it is made from.
type extraction struct {
	*Extractions
	path      string
	folder    *folder
	bundle    *os.File
	attempted bool
	parent    *folder
	held      *stage.Held
	tools     Tools
	lease     *writer
	// loose says that a child may still write here.
	loose bool
}

// Begin makes the folder. Everything that can refuse without one goes first.
func (e *Extractions) Begin(ctx context.Context, root, handle string, archive download.Archive) (client.PackageExtraction, error) {
	if err := ctx.Err(); err != nil {
		return nil, refusal(ctx, err)
	}
	tools, err := e.tools(ctx)
	if err != nil {
		return nil, refusal(ctx, err)
	}
	if err := tools.recheck(ctx); err != nil {
		return nil, refusal(ctx, err)
	}
	parent, err := openFolder(root, false)
	if err != nil {
		return nil, refusal(ctx, err)
	}
	made, err := e.begin(ctx, parent, handle, archive, tools)
	if err != nil {
		parent.close()
		return nil, refusal(ctx, err)
	}
	return made, nil
}

func (e *Extractions) begin(ctx context.Context, parent *folder, handle string, archive download.Archive, tools Tools) (*extraction, error) {
	names, err := e.system.list(parent.file, maxEntries+1)
	if err != nil && !ended(err) {
		return nil, err
	}
	extractions := 0
	for _, name := range names {
		if strings.HasPrefix(name, lease.Prefix) {
			extractions++
		}
	}
	if extractions > maxExtractions || len(names) > maxEntries {
		return nil, download.Refuse(selection.StageUnavailable, download.ReasonCapacity)
	}
	digest := e.digest
	if tools.Pin != nil {
		if digest, err = tools.Pin(); err != nil {
			return nil, err
		}
	}
	extractor, err := pinned(tools.Extractor, digest)
	if err != nil {
		return nil, err
	}
	// The lease names this process, so its start is read before there is a
	// folder: one that cannot be read leaves nothing behind.
	owner, present, err := e.start(ctx, e.own)
	if err != nil || !present {
		return nil, errors.Join(errStart, err)
	}
	held, err := e.archives.OpenContext(ctx, parent.path, handle, archive)
	if err != nil {
		// Nothing was made, so nothing is unknown: the archive is not usable.
		return nil, download.Refuse(selection.PackageMismatch, download.ReasonHandle)
	}
	if err := ctx.Err(); err != nil {
		held.Close()
		return nil, err
	}
	x := &extraction{Extractions: e, parent: parent, held: held, tools: tools}
	if err := x.make(owner, extractor); err != nil {
		held.Close()
		if x.folder != nil {
			if left := x.Remove(); left != nil {
				return nil, left
			}
		}
		return nil, err
	}
	return x, nil
}

func (x *extraction) make(owner lease.Child, extractor []byte) error {
	name := lease.Prefix + rand.Text()[:6]
	if err := x.parent.root.Mkdir(name, 0o700); err != nil {
		return err
	}
	x.path = filepath.Join(x.parent.path, name)
	made, err := openFolder(x.path, true)
	if err != nil {
		// An empty folder that was changed at once: not ours to remove.
		return download.Uncertain(download.ReasonCleanup)
	}
	x.folder = made
	var zone *string
	if name, set := os.LookupEnv("TZ"); set {
		zone = &name
	}
	x.lease = newWriter(x.folder.root, lease.New(owner, x.held.Path(), zone, x.now().UnixMilli()), x.system.write)
	if err := x.lease.publish(); err != nil {
		return err
	}
	// No other child may be started while the copy is open for writing: it would
	// hold the copy open too, and an open file cannot be executed.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return create(x.folder.root, extractorCopy, 0o700, extractor, x.system.write)
}

func (t Tools) recheck(ctx context.Context) error {
	if t.Recheck == nil {
		return nil
	}
	return t.Recheck(ctx)
}

func (x *extraction) Root() string { return x.path }

func (x *extraction) PinArchive(ctx context.Context) (client.ArchivePin, error) {
	return x.archives.Repin(ctx, x.parent.path, x.held)
}

func (x *extraction) Close() { x.held.Close() }

func (x *extraction) Document(name string, limit int64, digest string) ([]byte, error) {
	data, err := document(x.folder.root, name, limit)
	if err != nil {
		return nil, rejection(err)
	}
	if digest != "" && sum(data) != digest {
		return nil, download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	}
	return data, nil
}
