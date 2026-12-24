//go:build !darwin && !linux

package session

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// ErrExists refuses a Create over a record that is already there.
var ErrExists = failure.New(failure.Refused, "CONTEXT_RECORD_EXISTS")

var errUnsupported = failure.New(failure.Unavailable, "CONTEXT_STORE_UNSUPPORTED")

// Stored is a record as it was read.
type Stored struct {
	Value any
	Data  []byte
}

// Disk has no adapter here: nothing is read or written.
type Disk struct{}

func (Disk) Read(string, Class) (Stored, bool, error) { return Stored{}, false, errUnsupported }
func (Disk) Hold(context.Context, string, time.Duration) (func(), error) {
	return nil, errUnsupported
}
func (Disk) Directory(string) error                            { return errUnsupported }
func (Disk) Replace(string, Class, []byte, func() error) error { return errUnsupported }
func (Disk) Create(string, Class, []byte, func() error) error  { return errUnsupported }
func (Disk) Resync(string) error                               { return errUnsupported }
func (Disk) Durable(string) error                              { return errUnsupported }
func (Disk) sync(string) error                                 { return errUnsupported }
func (Disk) Private(string, Code) (bool, error)                { return false, errUnsupported }

// alive cannot prove a process dead here.
func alive(int64) bool { return true }
