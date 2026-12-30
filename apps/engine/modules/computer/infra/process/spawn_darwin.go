//go:build darwin

package process

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// livingMembers counts the processes of a group that are no zombies, whoever
// they belong to.
func livingMembers(group int) (int, error) {
	const zombie = 5 // SZOMB of sys/proc.h.
	members, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", group)
	living := 0
	for _, member := range members {
		if member.Proc.P_stat != zombie {
			living++
		}
	}
	return living, err
}

func configure(cmd *exec.Cmd) error {
	// A dedicated group prevents inheriting the backend's group. We never signal
	// its numeric PGID or infer cohort completion after the leader is reaped.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return nil
}
func exitDetails(state *os.ProcessState) exit {
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok {
		return exit{}
	}
	if status.Signaled() {
		return exit{Signal: int(status.Signal()), Waited: true}
	}
	if status.Exited() {
		code := status.ExitStatus()
		return exit{Code: &code, Waited: true}
	}
	return exit{}
}

type nativeBoundary struct{ qualification Qualification }
type nativeChild struct{ command *exec.Cmd }

func (n nativeBoundary) Start(ctx context.Context, command Command, check func(context.Context) error, stdout, stderr io.Writer) (owned, error) {
	if ctx == nil || ctx.Err() != nil || check == nil {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	launch, err := selectedLaunch(n.qualification, command)
	if err != nil {
		return nil, refusalAt(err, processdomain.RefusalConfinementPolicy)
	}
	closeMeasurements, err := measureLaunch(ctx, command, launch)
	if err != nil {
		return nil, err
	}
	defer closeMeasurements()
	if ctx.Err() != nil {
		return nil, refusalAt(nil, processdomain.RefusalAdmissionPolicy)
	}
	if err := launch.qualification.Qualify(ctx, copyCommand(launch.command)); err != nil {
		return nil, refusalAt(err, processdomain.RefusalConfinementPolicy)
	}
	cmd := exec.Command(launch.command.Executable, launch.command.Args...)
	cmd.Env = append([]string{}, command.Environment...)
	cmd.Dir = command.Cwd
	cmd.Stdin = bytes.NewReader(command.Input)
	cmd.Stdout, cmd.Stderr = &drainWitness{writer: stdout}, &drainWitness{writer: stderr}
	// A root can exit while descendants keep pipes open. Bounded drain is not
	// descendant/group termination proof and cannot turn into terminal-complete.
	cmd.WaitDelay = time.Second
	if err = configure(cmd); err != nil {
		return nil, err
	}
	if ctx.Err() != nil || check(ctx) != nil {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	// Exactly one native attempt. CommandContext/default cancellation is avoided
	// because all signalling belongs to the retained owning handle below.
	if err = cmd.Start(); err != nil {
		return nil, &processdomain.NativeFailure{Unknown: true}
	}
	return &nativeChild{command: cmd}, nil
}
func (n *nativeChild) Wait() (exit, error) {
	err := n.command.Wait()
	if n.command.ProcessState == nil {
		return exit{}, &processdomain.NativeFailure{Unknown: true}
	}
	result := exitDetails(n.command.ProcessState)
	result.Drained = commandOutputDrained(n.command, err)
	return result, nil
}
func (n *nativeChild) Kill() error { return n.command.Process.Kill() }

// No startup cache, symlink, writable group/world executable or inherited lookup.
func pinnedExecutable(pin ExecutablePin) (*os.File, error) {
	file, err := os.OpenFile(pin.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalExecutableIntegrity}
	}
	refuse := func() (*os.File, error) {
		file.Close()
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalExecutableIntegrity}
	}
	physical, err := platformDescriptorPath(file.Fd())
	if err != nil || physical != pin.Path {
		return refuse()
	}
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0111 == 0 || before.Mode().Perm()&0022 != 0 || before.Size() > 128*1024*1024 {
		return refuse()
	}
	identity, ok := before.Sys().(*syscall.Stat_t)
	if !ok || !platformExecutableLinksAllowed(pin.Path, identity.Uid, uint64(identity.Nlink)) || (identity.Uid != 0 && int(identity.Uid) != os.Geteuid()) {
		return refuse()
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, io.LimitReader(file, 128*1024*1024+1)); err != nil || hex.EncodeToString(hash.Sum(nil)) != pin.SHA256 {
		return refuse()
	}
	after, err := file.Stat()
	named, namedErr := os.Lstat(pin.Path)
	if err != nil || namedErr != nil || !os.SameFile(before, after) || !os.SameFile(after, named) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || named.Mode()&os.ModeSymlink != 0 {
		return refuse()
	}
	afterIdentity, afterOK := after.Sys().(*syscall.Stat_t)
	namedIdentity, namedOK := named.Sys().(*syscall.Stat_t)
	if !afterOK || !namedOK || afterIdentity.Nlink != identity.Nlink || namedIdentity.Nlink != identity.Nlink ||
		afterIdentity.Uid != identity.Uid || namedIdentity.Uid != identity.Uid || after.Mode() != before.Mode() || named.Mode() != before.Mode() {
		return refuse()
	}
	return file, nil
}

type nativeWatchdogHost struct{}

func (nativeWatchdogHost) Start(ctx context.Context, engine ExecutablePin, cwd string, check func() error) (watchdogProcess, watchdogChannel, error) {
	image, err := pinnedExecutable(engine)
	if err != nil {
		return nil, nil, err
	}
	defer image.Close() // Retain measured bytes through the single helper start.
	return startWatchdog(ctx, engine.Path, cwd, check)
}
