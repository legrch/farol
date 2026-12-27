//go:build darwin

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

var (
	errChannelUnavailable = errors.New("desktop_lifetime_channel_unavailable")
	errChannelInvalid     = errors.New("desktop_lifetime_binding_invalid")
	errChannelUnknown     = errors.New("desktop_lifetime_binding_unknown")
)

// Channel is the engine's end of the launcher's two private pipes. The desktop
// holds the same pipes: it still announces its Quit on the first and reads
// nothing from the second. An echo that is not exactly the frame, or that never
// came, ends the channel for good.
type Channel struct {
	busy          sync.Mutex
	send, receive *os.File // nil once the channel ended
}

var _ client.HelperLifetime = (*Channel)(nil)

// NewChannel owns both files from now on and closes what it cannot use. Call it
// before this process starts any other: until then a child would inherit them.
func NewChannel(send, receive *os.File) *Channel {
	c := &Channel{send: adopt(send, unix.O_WRONLY), receive: adopt(receive, unix.O_RDONLY)}
	if c.send == nil || c.receive == nil {
		c.end()
	}
	return c
}

// adopt moves a pipe with this access to a private descriptor that no child
// inherits and that has deadlines. The desktop shares the O_NONBLOCK of the pipe,
// and Node has set it already.
func adopt(file *os.File, access int) *os.File {
	if file == nil {
		return nil
	}
	defer file.Close()
	private := -1
	raw, err := file.SyscallConn()
	if err != nil {
		return nil
	}
	if raw.Control(func(fd uintptr) {
		unix.CloseOnExec(int(fd))
		var is unix.Stat_t
		flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
		if err != nil || flags&unix.O_ACCMODE != access || unix.Fstat(int(fd), &is) != nil || is.Mode&unix.S_IFMT != unix.S_IFIFO {
			return
		}
		if private, err = unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 3); err != nil {
			private = -1
		}
	}) != nil || private < 0 {
		return nil
	}
	if unix.SetNonblock(private, true) != nil {
		_ = unix.Close(private)
		return nil
	}
	return os.NewFile(uintptr(private), "desktop-lifetime")
}

// end needs busy, or an owner that nobody shares yet.
func (c *Channel) end() {
	for _, file := range []*os.File{c.send, c.receive} {
		if file != nil {
			_ = file.Close()
		}
	}
	c.send, c.receive = nil, nil
}

// idle is whether the launcher still holds both pipes and has said nothing that
// was not asked for. It needs busy.
func (c *Channel) idle() bool {
	if c.send == nil || c.receive == nil {
		return false
	}
	for _, file := range []*os.File{c.send, c.receive} {
		raw, err := file.SyscallConn()
		if err != nil {
			return false
		}
		quiet := false
		if err := raw.Control(func(fd uintptr) {
			// macOS reports a reader that left only to who asks for room.
			look := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
			if file == c.receive {
				look[0].Events = unix.POLLIN
			}
			for {
				n, err := unix.Poll(look, 0)
				if err != unix.EINTR {
					quiet = err == nil && (n == 0 || look[0].Revents == unix.POLLOUT)
					return
				}
			}
		}); err != nil || !quiet {
			return false
		}
	}
	return true
}

// Available is false while a helper is being retained, too: a second one would
// be refused.
func (c *Channel) Available() bool {
	if c == nil || !c.busy.TryLock() {
		return false
	}
	defer c.busy.Unlock()
	if !c.idle() {
		c.end()
		return false
	}
	return true
}

func (c *Channel) Retain(ctx context.Context, request release.HelperRequest, helper release.HelperSelfIdentity) error {
	if c == nil || ctx == nil || !c.busy.TryLock() {
		return errChannelUnavailable
	}
	defer c.busy.Unlock()
	if !c.idle() {
		c.end()
		return errChannelUnavailable
	}
	until, bounded := ctx.Deadline()
	until = time.UnixMilli(until.UnixMilli()) // as the frame says it
	if !bounded || ctx.Err() != nil || !time.Now().Before(until) {
		return errChannelUnavailable
	}
	frame, err := bindingFrame(request, helper, until)
	if err != nil {
		return err
	}
	if !c.exchange(ctx, frame, until) {
		c.end()
		return errChannelUnknown
	}
	return nil
}

// exchange has the only writer and the only reader of this process: busy holds
// for the whole frame, which may take several writes, and for its echo.
func (c *Channel) exchange(ctx context.Context, frame []byte, until time.Time) bool {
	if c.send.SetWriteDeadline(until) != nil || c.receive.SetReadDeadline(until) != nil {
		return false
	}
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(interrupted)
		past := time.Unix(1, 0)
		_ = c.send.SetWriteDeadline(past)
		_ = c.receive.SetReadDeadline(past)
	})
	defer func() {
		if !stop() {
			<-interrupted
		}
	}()
	if _, err := c.send.Write(frame); err != nil {
		return false
	}
	echo := make([]byte, 0, len(frame)+1)
	for len(echo) < len(frame) {
		n, err := c.receive.Read(echo[len(echo):cap(echo)])
		echo = echo[:len(echo)+n]
		if err != nil || !bytes.HasPrefix(frame, echo) {
			return false
		}
	}
	return time.Now().Before(until)
}

// bindingFrame is the one canonical line that the launcher reads.
func bindingFrame(r release.HelperRequest, helper release.HelperSelfIdentity, until time.Time) ([]byte, error) {
	location := "legacy"
	if r.InstallLocation != nil {
		location = *r.InstallLocation
	}
	build := func(b release.HelperBuild) frameBuild {
		return frameBuild{BuildID: b.BuildID, Digest: b.Digest, Version: b.Version}
	}
	line, err := json.Marshal(frameBinding{Schema: "farol.desktop-helper-lifetime/1", OperationID: r.OperationID, Action: r.Action, Location: location,
		Source: build(r.Source), Target: build(r.Target),
		Predecessor: frameProcess{PID: int(r.PID), Start: r.ProcessStart}, Helper: frameProcess{PID: int(helper.PID), Start: helper.ProcessStart},
		Deadline: until.UnixMilli()})
	if err != nil || len(line) >= frameLimit {
		return nil, errChannelInvalid
	}
	return append(line, '\n'), nil
}
