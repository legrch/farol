//go:build darwin || linux

package delivery

import (
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
)

// Publisher reads the two records of a signed profile. Nothing here writes them.
func (r *Repo) Publisher(root string) installdomain.SignedRecords {
	look := func(name string) installdomain.SignedFile {
		data, _, err := r.read(root, name)
		return installdomain.SignedFile{Present: err != nil || data != nil, Data: data}
	}
	return installdomain.SignedRecords{Baseline: look(installdomain.BaselineFile), Publisher: look(installdomain.PublisherFile)}
}
