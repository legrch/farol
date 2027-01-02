//go:build darwin || linux

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
)

// chatGPTEntry is the digest of the script that OpenAI's ChatGPT.app installs as bin/codex of a release.
const chatGPTEntry = "50ab38ba21d0d9f8346f32f41848382f15b556190f3c7a07e885a4fb73e379c8"

// prove measures what the answer names: the socket of this user, and behind the
// managed name an executable of the package folder that OpenAI signed, which is
// the managed file or the program that its known entry script runs.
func (d *Daemon) prove(ctx context.Context, home string, answer codex.DaemonAnswer) (codex.Server, error) {
	mismatch := failure(codex.DaemonIdentityMismatch)
	server, admitted := answer.Judge(home)
	if !admitted {
		return codex.Server{}, mismatch
	}
	owner := uint32(os.Getuid())
	socket, err := boundaryclient.Find(d.sockets, server.Socket)
	if err != nil {
		return codex.Server{}, mismatch
	}
	server.ServerIdentity = boundaryclient.Server(socket)
	// Codex names its current release through a link; what it leads to counts.
	managed, err := filepath.EvalSymlinks(server.ManagedPath)
	if err != nil || !strings.HasPrefix(managed, codex.DaemonPackage(home)+"/") {
		return codex.Server{}, mismatch
	}
	// admit is the stamp of a file that only this user may have written.
	admit := func(path string) (filesystemclient.Stamp, bool) {
		info, file, err := filesystemclient.Metadata(path)
		if err != nil || !info.Mode().IsRegular() || file.Uid != owner || info.Mode().Perm()&0o022 != 0 || info.Size() <= 0 {
			return filesystemclient.Stamp{}, false
		}
		stamp, err := stamped(path)
		return stamp, err == nil
	}
	entry, admitted := admit(managed)
	if !admitted {
		return codex.Server{}, mismatch
	}
	program, err := serverProgram(ctx, home, managed, entry)
	if err != nil {
		return codex.Server{}, failure(unproven(ctx))
	}
	stamp, admitted := admit(program)
	if !admitted {
		return codex.Server{}, mismatch
	}
	digest, err := d.proven(ctx, program, stamp)
	if err != nil {
		return codex.Server{}, err
	}
	if after, err := stamped(program); err != nil || after != stamp {
		return codex.Server{}, mismatch
	}
	if after, err := stamped(managed); err != nil || after != entry {
		return codex.Server{}, mismatch
	}
	server.ManagedPath, server.ManagedDigest = program, digest
	return server, nil
}

// serverProgram is the file to prove as the server: the managed file itself, or,
// where that is exactly the entry script of ChatGPT.app at bin/codex of a
// release, the program of that release which the script runs.
func serverProgram(ctx context.Context, home, managed string, stamp filesystemclient.Stamp) (string, error) {
	release := filepath.Dir(filepath.Dir(managed))
	if managed != release+"/bin/codex" || filepath.Dir(release) != codex.DaemonPackage(home)+"/releases" || stamp.Size > 4<<10 {
		return managed, nil
	}
	value, err := measured(ctx, managed, stamp)
	if err != nil || value != chatGPTEntry {
		return managed, err
	}
	return release + "/CodexCLI.app/Contents/MacOS/codex", nil
}

// unproven says why a file could not be proven: the flight's time ran out, or it
// is not the file.
func unproven(ctx context.Context) string {
	if ctx.Err() != nil {
		return codex.DaemonUnavailable
	}
	return codex.DaemonIdentityMismatch
}

// proven is the digest of the file with that stamp, once OpenAI's signature on it
// was verified. Both are kept only of a file that had settled before either was
// asked, as a boundary keeps its measurement.
func (d *Daemon) proven(ctx context.Context, path string, stamp filesystemclient.Stamp) (string, error) {
	if d.digest.value != "" && d.digest.stamp == stamp {
		return d.digest.value, nil
	}
	began := time.Now()
	inspection := d.signatures.Inspect(ctx, path)
	if inspection.Unfinished {
		return "", failure(codex.DaemonUnavailable)
	}
	if codex.Classify(inspection) != codex.SignedByOpenAI {
		return "", failure(codex.DaemonIdentityMismatch)
	}
	value, err := measured(ctx, path, stamp)
	if err != nil {
		return "", failure(unproven(ctx))
	}
	if began.Sub(time.Unix(stamp.Changed.Unix())) > boundaryclient.Settled {
		d.digest.stamp, d.digest.value = stamp, value
	}
	return value, nil
}

// measured is the digest of the file with that stamp.
func measured(ctx context.Context, path string, stamp filesystemclient.Stamp) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	same := func() bool {
		var opened unix.Stat_t
		return unix.Fstat(int(file.Fd()), &opened) == nil && filesystemclient.Identity(opened) == stamp
	}
	if !same() {
		return "", domain.ErrIdentity
	}
	sum := sha256.New()
	buffer := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := file.Read(buffer)
		_, _ = sum.Write(buffer[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if !same() {
		return "", domain.ErrIdentity
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
