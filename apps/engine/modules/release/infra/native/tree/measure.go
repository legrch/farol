package tree

import (
	"context"
	"os"
	"path/filepath"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"golang.org/x/sys/unix"
)

// Measurer measures a tree named by its path, for a caller that holds no
// handle of it.
type Measurer struct{}

var _ client.TreeMeasure = Measurer{}

// Measure reads the whole tree at path, as Verify does, and refuses one whose
// farol.tree-digest/v2 is not treeSHA256. It reads no identity document. The
// caller vouches for the directories above path; the tree and the directory
// that holds it are opened without following a link. Nothing is remembered:
// every call reads the tree again, until ctx ends.
func (Measurer) Measure(ctx context.Context, path, treeSHA256 string) (failure error) {
	if err := canceled(ctx); err != nil {
		return err
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !component(filepath.Base(path)) || !hexdigest.Valid(treeSHA256) {
		return refuse(CodeInput)
	}
	parent, err := os.OpenFile(filepath.Dir(path), dirFlags, 0)
	if err != nil {
		return refuse(CodeIO)
	}
	defer func() { failure = finishCleanup(ctx, failure, parent.Close()) }()
	app, err := os.OpenFile(path, unix.O_NONBLOCK|dirFlags, 0)
	if err != nil {
		return refuse(CodeIO)
	}
	defer func() { failure = finishCleanup(ctx, failure, app.Close()) }()
	v := &Verifier{parent: parent, app: app, leaf: filepath.Base(path),
		expected: Expected{TreeSHA256: treeSHA256}, measured: true}
	_, err = v.Verify(ctx)
	return err
}

// Seen is told of an entry before it is measured: the open folder that has it, its
// path in the tree and its inode.
type Seen func(folder int, path string, inode uint64) error

// Held measures, as Measure does, the tree that app holds open and that has the name
// in parent. It tells seen of every entry, and the first error of seen ends it.
func Held(ctx context.Context, parent, app *os.File, name, treeSHA256 string, seen Seen) error {
	if parent == nil || app == nil || seen == nil || !component(name) || !hexdigest.Valid(treeSHA256) {
		return refuse(CodeInput)
	}
	v := &Verifier{parent: parent, app: app, leaf: name, expected: Expected{TreeSHA256: treeSHA256}, measured: true, seen: seen}
	_, err := v.Verify(ctx)
	return err
}
