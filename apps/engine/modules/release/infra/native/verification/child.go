//go:build unix

package verification

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
)

const maxOutput = 8192

var (
	errOutput = errors.New("the child printed more than it may")
	errLoose  = errors.New("the child was killed and is not known to have ended")
	// The extractor names the error of the disk only in its oldest form.
	roomForm = regexp.MustCompile(`(?m)^ARCHIVE_REFUSED:\[Errno (28|69)\]`)
)

// output keeps what a child prints, up to its bound. More than that ends the child.
type output struct {
	kept bytes.Buffer
	over func()
}

func (o *output) Write(p []byte) (int, error) {
	if o.kept.Len()+len(p) > maxOutput {
		o.over()
		return 0, errOutput
	}
	return o.kept.Write(p)
}

// run starts one child and waits for its end. The lease says that a child comes
// before there is one, and names it right after. An error that is errLoose says
// that the child may still be there.
func (x *extraction) run(ctx context.Context, command func(context.Context) *exec.Cmd, environment ...string) (stdout, stderr []byte, err error) {
	if err := x.lease.revise(x.lease.lease.Announce(x.now().UnixMilli())); err != nil {
		return nil, nil, err
	}
	bounded, cancel := context.WithTimeout(ctx, x.limit)
	defer cancel()
	out, complaint := &output{over: cancel}, &output{over: cancel}
	child := command(bounded)
	child.Dir, child.Env = "/", environment
	child.Stdout, child.Stderr = out, complaint
	// A pipe that somebody else holds open does not keep an ended child waiting.
	child.WaitDelay = time.Second
	if err := child.Start(); err != nil {
		return nil, nil, err
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	// A lease that cannot be written stays announced: nobody will then take the
	// folder for one whose children are all known.
	pid := int64(child.Process.Pid)
	if x.lease.revise(x.lease.lease.List(pid, x.now().UnixMilli())) == nil {
		// A start that cannot be read leaves the child listed without one.
		if identity, present, err := x.start(ctx, pid); err == nil && present {
			_ = x.lease.revise(x.lease.lease.Identify(identity, x.now().UnixMilli()))
		}
	}
	select {
	case err = <-done:
	case <-bounded.Done():
		select {
		case err = <-done:
		case <-time.After(x.grace):
			x.loose = true
			return nil, nil, errLoose
		}
	}
	if err != nil && ctx.Err() != nil {
		err = download.Refuse(selection.Interrupted, download.ReasonCancelled)
	}
	return out.kept.Bytes(), complaint.kept.Bytes(), err
}

// Extract runs the copy of the reviewed extractor. It is given the name of the
// archive, because it takes nothing else, and admits by itself only a file whose
// size and digest are the release's, through the one descriptor it reads. The
// archive stays held here meanwhile, and its name must still lead to it at the
// end.
func (x *extraction) Extract(ctx context.Context) ([]byte, error) {
	archive := x.held.Archive()
	stdout, stderr, err := x.run(ctx, func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, filepath.Join(x.path, extractorCopy),
			x.held.Path(), x.path, strconv.FormatInt(archive.Size, 10), archive.SHA256)
	}, "PATH=/usr/bin:/bin")
	switch {
	case errors.Is(err, errLoose):
		return nil, download.Uncertain(download.ReasonCleanup)
	case err != nil && x.outOfRoom(stderr):
		return nil, download.Refuse(selection.DiskFull, download.ReasonDisk)
	case err != nil:
		return nil, refusal(err)
	case !x.held.Unchanged():
		return nil, download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	}
	return stdout, nil
}

// outOfRoom is whether the extractor failed for want of room. It says only that
// it could not read or write, and it removes what it had written. With less room
// left than the package takes unpacked, that was the disk: an archive of Farol
// unpacks to less than four times its size.
func (x *extraction) outOfRoom(stderr []byte) bool {
	if roomForm.Match(stderr) {
		return true
	}
	if !bytes.Contains(stderr, []byte("ARCHIVE_REFUSED:ARCHIVE_IO_FAILED")) {
		return false
	}
	room, err := x.system.free(x.parent.path)
	return err == nil && room < 4*x.held.Archive().Size
}

func free(path string) (int64, error) {
	var disk unix.Statfs_t
	if err := unix.Statfs(path, &disk); err != nil {
		return 0, err
	}
	return int64(disk.Bavail) * int64(disk.Bsize), nil
}

// Measure runs the content verifier of the running installation. It reads the
// whole bundle: its digest, its entries, the build it names, its signature state
// and the runtime inside. Nothing of the package is executed.
func (x *extraction) Measure(ctx context.Context, m selection.Manifest) ([]byte, error) {
	if err := x.tools.recheck(ctx); err != nil {
		return nil, refusal(err)
	}
	stdout, _, err := x.run(ctx, func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, x.tools.Node,
			x.tools.Verifier, filepath.Join(x.path, verification.Artifact), filepath.Join(x.path, verification.App),
			m.Version, m.BuildVersion, verification.Channel(m.Channel))
	}, "PATH=/usr/bin:/bin", "ELECTRON_RUN_AS_NODE=1", "ELECTRON_NO_ASAR=1")
	switch {
	case errors.Is(err, errLoose):
		return nil, download.Uncertain(download.ReasonCleanup)
	case err != nil:
		return nil, refusal(err)
	}
	return stdout, nil
}
