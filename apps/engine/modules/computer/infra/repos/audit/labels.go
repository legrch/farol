//go:build darwin || linux

package audit

import (
	"os"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/limit"
)

// ListLabels reads the owner's workspace index. A missing or unreadable one labels
// nothing, and one damaged label grants nothing to the others.
func (r *Repo) ListLabels() []audit.Label {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.validate() != nil {
		return nil
	}
	file, info, err := r.open(labelsFile, os.O_RDONLY)
	if err != nil {
		return nil
	}
	defer file.Close()
	if info.Size() > labelsBytes {
		return nil
	}
	data, err := limit.Read(file, labelsBytes)
	if err != nil {
		return nil
	}
	return decodeLabels(data)
}

// SaveLabels replaces the owner's workspace index.
func (r *Repo) SaveLabels(labels []audit.Label) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.prepare(); err != nil {
		return err
	}
	return r.replace(labelsFile, encodeLabels(labels))
}
