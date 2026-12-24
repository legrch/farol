package recovery

import (
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// renameArchive never replaces a name and follows no link: it takes one name to
// one name against the pinned root. A kernel or filesystem without the flag
// refuses the rename. The pending intent is already durable by then, so the
// preservation around it stays unknown.
func renameArchive(parent int, chat, archive string) error {
	return descriptor.Rename(parent, chat, parent, archive, unix.RENAME_NOREPLACE)
}
