//go:build !darwin && !linux

// Package audit keeps the operations log on disk, on darwin and linux alone.
package audit

import (
	"errors"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

var errUnsupported = errors.New("operations log unsupported")

// Repo refuses every write here.
type Repo struct{}

var _ repoport.Audit = (*Repo)(nil)

// New returns a repository that stores nothing.
func New(string, audit.Limits, func() time.Time) *Repo {
	return &Repo{}
}

func (*Repo) Append([]audit.Entry) error {
	return errUnsupported
}

func (*Repo) Prune() error { return errUnsupported }
func (*Repo) Read(repoport.ReadParams) audit.Read {
	return audit.Read{Incomplete: true}
}

func (*Repo) Mark(...string) (string, bool) {
	return "", false
}

func (*Repo) Labels() []audit.Label { return nil }

func (*Repo) SaveLabels([]audit.Label) error {
	return errUnsupported
}

func (*Repo) SaveCounters(repoport.SaveCountersParams) error {
	return errUnsupported
}

func (*Repo) Writer() string { return "" }
func (*Repo) NewID() string  { return "" }
