//go:build darwin || linux

package updater

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/legrch/netgex/command"
	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/install"
	domain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/farol/pkg/profile"
)

const InstallationName = "apply-closed-release"

// InstallationFiles are borrowed only during Apply, in the same order as
// the trusted launcher's descriptors 4-7. The JSON input arrives on fd3.
// These are separate from the internal helper's channels and lifetime locks.
type InstallationFiles struct {
	Application, Metadata, Private, Recovery *os.File
}

// InstallationDependencies represents one invocation. Wrapping a copy in
// another command cannot reopen its descriptors after any refusal.
type InstallationDependencies struct {
	ports   InstallationPorts
	started *atomic.Bool
}

func BindInstallation(ports InstallationPorts) InstallationDependencies {
	return InstallationDependencies{ports: ports, started: new(atomic.Bool)}
}

type InstallationPorts struct {
	BuildID string
	Decode  func([]byte, string) (domain.Installation, error)
	Apply   func(context.Context, profile.Binding, domain.Installation, InstallationFiles) (*delivery.ApplyResult, error)
}

// VacantInstallation assembles the explicit offline-only invocation. A live
// owner makes the existing lifetime claim fail. There is no probe/unlock
// window, forwarding attempt, second lease acquisition or retry on refusal.
func VacantInstallation(buildID string, decode func([]byte, string) (domain.Installation, error),
	bind func(context.Context, profile.Binding, domain.Installation, InstallationFiles) (delivery.Installation, error)) InstallationDependencies {
	// Even multiple command wrappers around this one binding get only one loan.
	var spent atomic.Bool
	return BindInstallation(InstallationPorts{BuildID: buildID, Decode: decode,
		Apply: func(ctx context.Context, b profile.Binding, i domain.Installation, files InstallationFiles) (*delivery.ApplyResult, error) {
			if !spent.CompareAndSwap(false, true) || bind == nil || ctx == nil || ctx.Err() != nil ||
				!profile.ValidBinding(b) || !i.Advances(buildID) || !domain.ID(i.RecoveryID) {
				return nil, os.ErrInvalid
			}
			session := domain.RequestClosedUpdate()
			if session.ClaimIfVacant() != domain.ClaimProfile {
				return nil, os.ErrInvalid
			}
			cmd := delivery.ApplyCommand{RecoveryID: i.RecoveryID, Session: session, Source: i.Source, Path: i.ArchivePath, Manifest: append([]byte(nil), i.Manifest...)}
			service, err := bind(ctx, b, i, files)
			if err != nil {
				return nil, err
			}
			return service.Run(ctx, cmd)
		},
	})
}

// NewInstallation accepts a single explicit launch. Merely receiving an
// instruction does not prove that no Engine is running. The injected owner
// must establish the route, custody and closure before applying anything.
func NewInstallation(invocation InstallationDependencies) command.Command {
	d := invocation.ports
	return command.Command{Name: InstallationName, Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, _ io.Writer) (exit int) {
		if invocation.started == nil {
			return 2
		}
		if !invocation.started.CompareAndSwap(false, true) {
			return exitUnknown
		}
		start := time.Now()
		binding, valid := profile.ParseBinding(args, d.BuildID)
		if !valid || d.Decode == nil || d.Apply == nil || out == nil || len(d.BuildID) != 64 || strings.ToLower(d.BuildID) != d.BuildID {
			return 2
		}
		if _, err := hex.DecodeString(d.BuildID); err != nil {
			return 2
		}
		ctx, cancel := context.WithDeadline(context.Background(), start.Add(domain.EntryBudget))
		defer cancel()
		defer func() {
			if recover() != nil {
				exit = exitUnknown
			}
		}()
		reply, code := receiveInstallation(ctx, start.Add(10*time.Second), binding, d, out)
		if code != exitSucceeded {
			return code
		}
		return confirmInstallation(ctx, out, reply)
	}}
}

// Claim all inputs before reading the frame. An fd reused by this process
// already has CLOEXEC and must be left alone. All claimed descriptors close
// before the result is exposed, even when the owner fails or panics.
func receiveInstallation(ctx context.Context, readUntil time.Time, binding profile.Binding, d InstallationPorts, out io.Writer) (reply map[string]string, exit int) {
	var raw [4]int
	var files [4]*os.File
	entered := false
	defer func() {
		var closeErr error
		for i, fd := range raw {
			if files[i] != nil {
				closeErr = errors.Join(closeErr, files[i].Close())
			} else if fd != 0 {
				closeErr = errors.Join(closeErr, unix.Close(fd))
			}
		}
		if closeErr != nil {
			exit = exitRefused
			if entered {
				exit = exitUnknown
			}
		}
	}()
	frame, err := pipe.Claim(3, "closed-update")
	valid := err == nil
	if valid {
		defer frame.Close()
	}
	// A refused early descriptor must not strand the remaining loans.
	// Keep scanning only inherited slots, before opening anything else.
	for i, kind := range []uint32{unix.S_IFDIR, unix.S_IFREG, unix.S_IFDIR, unix.S_IFDIR} {
		fd := 4 + i
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC != 0 {
			valid = false
			continue
		}
		raw[i] = fd
		if _, err = unix.FcntlInt(uintptr(fd), unix.F_SETFD, flags|unix.FD_CLOEXEC); err != nil {
			valid = false
			continue
		}
		access, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		var st unix.Stat_t
		if err != nil || access&unix.O_ACCMODE != unix.O_RDONLY || unix.Fstat(fd, &st) != nil || uint32(st.Mode)&unix.S_IFMT != kind {
			valid = false
		}
	}
	if !valid {
		return nil, exitRefused
	}
	data, err := frame.Read(readUntil, domain.InstallationLimit)
	if err != nil || ctx.Err() != nil {
		return nil, exitRefused
	}
	request, err := d.Decode(data, d.BuildID)
	if err != nil || !request.Advances(d.BuildID) || ctx.Err() != nil {
		return nil, exitRefused
	}
	for i, name := range []string{"closed-application", "closed-metadata", request.PrivateDirectory, request.RecoveryParent} {
		files[i] = os.NewFile(uintptr(raw[i]), name)
		if files[i] == nil {
			return nil, exitRefused
		}
	}
	// A known unusable transport is a refusal before any installation.
	// This cannot predict a lost reader after the operation has started.
	file, ok := out.(*os.File)
	if !ok || file == nil || !installationOutput(file.Fd()) || ctx.Err() != nil {
		return nil, exitRefused
	}
	entered = true
	result, err := d.Apply(ctx, binding, request, InstallationFiles{Application: files[0], Metadata: files[1], Private: files[2], Recovery: files[3]})
	if err != nil || ctx.Err() != nil || result == nil || !request.Matches(result.Operation, result.Helper) ||
		result.RecoveryID != request.RecoveryID || !domain.ID(result.RecoveryID) || !install.HexString(result.ProfileDigest, 64) {
		return nil, exitUnknown
	}
	return map[string]string{
		"artifactSha256": request.Target.Digest,
		"buildId":        request.Target.BuildID,
		"operationId":    result.Operation.ID,
		"profileDigest":  result.ProfileDigest,
		"recoveryId":     request.RecoveryID,
		"schema":         "farol.closed-update-result/1",
		"status":         "verified_closed",
	}, exitSucceeded
}

func installationOutput(fd uintptr) bool {
	var st unix.Stat_t
	if unix.Fstat(int(fd), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFIFO && st.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return false
	}
	flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
	return err == nil && (flags&unix.O_ACCMODE == unix.O_WRONLY || flags&unix.O_ACCMODE == unix.O_RDWR)
}

// A short or lost reply cannot be followed by a second write. The receiver
// must also require EOF and the original process's successful exit.
func confirmInstallation(ctx context.Context, out io.Writer, reply map[string]string) int {
	data, err := json.Marshal(reply)
	if err != nil || len(data)+1 > 512 || ctx.Err() != nil {
		return exitUnknown
	}
	line := append(data, '\n')
	if file, ok := out.(*os.File); ok {
		conn, err := file.SyscallConn()
		if err != nil {
			return exitUnknown
		}
		defer pipe.BrokenPipeIsAnError()()
		written := false
		if err = conn.Control(func(fd uintptr) {
			if !installationOutput(fd) || unix.SetNonblock(int(fd), true) != nil || ctx.Err() != nil {
				return
			}
			n, e := unix.Write(int(fd), line)
			written = e == nil && n == len(line)
		}); err != nil || !written {
			return exitUnknown
		}
	} else if n, err := out.Write(line); err != nil || n != len(line) {
		return exitUnknown
	}
	if ctx.Err() != nil {
		return exitUnknown
	}
	return exitSucceeded
}
