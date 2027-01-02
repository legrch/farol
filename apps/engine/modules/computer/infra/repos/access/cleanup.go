package access

import (
	"errors"
	"os"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"golang.org/x/sys/unix"
)

type storeFailure struct {
	cause error
}

func (e *storeFailure) Error() string {
	return unavailable().Error()
}

func (e *storeFailure) Unwrap() error {
	return errors.Join(unavailable(), e.cause)
}

// Kind is Refused to keep the wire status refused with COMPUTER_AUTHORITY_STORE_UNAVAILABLE; changing it to Unavailable is a separate error-migration decision.
func (e *storeFailure) Kind() kernel.Kind {
	if e == nil {
		return kernel.Unknown
	}
	return kernel.Refused
}

func refuse(causes ...error) error {
	return &storeFailure{cause: errors.Join(causes...)}
}

// Only a package test can replace a receipt on this instance. It must consume
// the exact disposable owner before injecting a lost receipt; this is not an
// alternate native engine, a global syscall override, or an OS refusal fixture.
type nativeCleanup struct {
	closeFD   func(int) error
	closeFile func(*os.File) error
}

func (c nativeCleanup) fd(fd int) error {
	if c.closeFD != nil {
		return c.closeFD(fd)
	}
	return unix.Close(fd)
}

func (d *disk) closeFile(file *os.File) error {
	var err error
	if d.cleanup.closeFile != nil {
		err = d.cleanup.closeFile(file)
	} else {
		err = file.Close()
	}
	if err == nil {
		return nil
	}
	failure := refuse(err)
	d.cleanupErr = errors.Join(d.cleanupErr, failure)
	return failure
}
