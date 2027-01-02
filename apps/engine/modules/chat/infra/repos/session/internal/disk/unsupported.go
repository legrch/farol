//go:build !darwin && !linux

package disk

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

// ErrExists refuses a Create over a record that is already there.
var ErrExists = failure.New(failure.Refused, "CONTEXT_RECORD_EXISTS")

var errUnsupported = failure.New(failure.Unavailable, "CONTEXT_STORE_UNSUPPORTED")

// Stored is a record as it was read.
type Stored struct {
	Value any
	Data  []byte
}

// Runner runs one step of a write.
type Runner func(step string, do func() error) error

// Direct runs the step.
func Direct(_ string, do func() error) error {
	return do()
}

// Disk has no adapter here: nothing is read or written.
type Disk struct{}

// Over is a Disk that runs no step.
func Over(Runner) Disk {
	return Disk{}
}

func (Disk) Read(string, Class) (Stored, bool, error) {
	return Stored{}, false, errUnsupported
}

func (Disk) Hold(context.Context, string, time.Duration) (func(), error) {
	return nil, errUnsupported
}

func (Disk) Directory(string) error {
	return errUnsupported
}

func (Disk) Replace(string, Class, []byte, func() error) error {
	return errUnsupported
}

func (Disk) Create(string, Class, []byte, func() error) error {
	return errUnsupported
}

func (Disk) Resync(string) error {
	return errUnsupported
}

func (Disk) Durable(string) error {
	return errUnsupported
}

func (Disk) Sync(string) error {
	return errUnsupported
}

func (Disk) Private(string, document.Code) (bool, error) {
	return false, errUnsupported
}

// Alive cannot prove a process dead here.
func Alive(int64) bool {
	return true
}
