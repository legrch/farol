//go:build darwin && cgo

package sparkle

/*
#cgo CFLAGS: -I${SRCDIR}/headers -fobjc-arc -fblocks
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/cgo"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func New(backend string) *client {
	path := C.CString(filepath.Clean(filepath.Join(backend, "../../../..")))
	defer C.free(unsafe.Pointer(path))
	host := C.inspectHost(path)
	defer C.free(unsafe.Pointer(host.version))
	defer C.free(unsafe.Pointer(host.build))
	return &client{
		place: update.Place{
			Framework:    host.framework != 0,
			Feed:         host.feed != 0,
			Key:          host.key != 0,
			Writable:     host.writable != 0,
			Translocated: host.translocated != 0,
		},
		installed: update.Release{
			Version: C.GoString(host.version),
			Build:   C.GoString(host.build),
		},
	}
}

func (c *client) Loop(run func() int) int {
	if !update.Possible(c.place) {
		return run()
	}
	result := make(chan int, 1)
	go func() {
		code := run()
		result <- code
		C.stopApplication(C.int(code))
	}()
	C.runApplication()
	return <-result
}

var errUpdate = errors.New("desktop_launcher_update_failed")

type cycle struct {
	offered func(update.Release) bool
	done    chan outcome
}

type outcome struct {
	staged bool
	err    error
}

//export acceptRelease
func acceptRelease(token C.uintptr_t, version, build *C.char) C.int {
	check := cgo.Handle(token).Value().(*cycle)
	if check.offered != nil && check.offered(update.Release{
		Version: C.GoString(version),
		Build:   C.GoString(build),
	}) {
		return 1
	}
	return 0
}

//export updateFailure
func updateFailure(summary *C.char) {
	// Keep a stalled diagnostic pipe off the AppKit thread. A broken pipe on
	// an owned descriptor above stderr cannot end the supervising process.
	fd, err := unix.FcntlInt(os.Stderr.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return
	}
	line := C.GoString(summary)
	go func() {
		stream := os.NewFile(uintptr(fd), "update-diagnostics")
		defer stream.Close()
		_, _ = fmt.Fprintf(stream, "desktop_launcher_update_failed %s\n", line)
	}()
}

//export finishCycle
func finishCycle(token C.uintptr_t, staged, failed C.int) {
	check := cgo.Handle(token).Value().(*cycle)
	result := outcome{staged: staged != 0}
	if failed != 0 {
		result.err = errUpdate
	}
	check.done <- result
}

func (c *client) Check(ctx context.Context, offered func(update.Release) bool) (bool, error) {
	if !update.Possible(c.place) {
		return false, nil
	}
	check := &cycle{
		offered: offered,
		done:    make(chan outcome, 1),
	}
	token := cgo.NewHandle(check)
	defer token.Delete()
	C.startCheck(C.uintptr_t(token))
	// Detach the callback on the main queue before releasing the Go handle.
	defer C.endCheck()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case result := <-check.done:
		return result.staged, result.err
	}
}

func (c *client) Install(ctx context.Context, reopen bool) error {
	if !update.Possible(c.place) {
		return nil
	}
	check := &cycle{done: make(chan outcome, 1)}
	token := cgo.NewHandle(check)
	defer token.Delete()
	C.approveUpdate(C.uintptr_t(token), C.bool(reopen))
	defer C.endCheck()
	// Normally Sparkle terminates the launcher. Bound a failed handoff.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case result := <-check.done:
		return result.err
	case <-time.After(30 * time.Second):
		return context.DeadlineExceeded
	}
}

func (c *client) Discard() {
	if update.Possible(c.place) {
		C.discardUpdate()
	}
}
