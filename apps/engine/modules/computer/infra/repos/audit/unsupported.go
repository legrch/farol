//go:build !darwin && !linux

// Package audit keeps the operations log on disk, on darwin and linux alone.
package audit

import (
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

var errUnsupported = errors.New("operations log unsupported")

// Repository refuses every write here.
type Repository struct{}

var _ repo.Audit = (*Repository)(nil)

// New returns a repository that stores nothing.
func New(string, audit.Limits, func() time.Time) *Repository { return &Repository{} }

func (*Repository) Append([]audit.Entry) error { return errUnsupported }
func (*Repository) Prune() error               { return errUnsupported }
func (*Repository) Read([]audit.Label, ...string) repo.AuditRead {
	return repo.AuditRead{Incomplete: true}
}
func (*Repository) Mark(...string) (string, bool)             { return "", false }
func (*Repository) Labels() []audit.Label                     { return nil }
func (*Repository) SaveLabels([]audit.Label) error            { return errUnsupported }
func (*Repository) SaveCounters(string, audit.Counters) error { return errUnsupported }
func (*Repository) Writer() string                            { return "" }
func (*Repository) NewID() string                             { return "" }
