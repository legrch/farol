//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"golang.org/x/sys/unix"
)

// asideNames is how many records one directory can keep set aside.
const asideNames = 1000

func asideName(number int) string {
	return "chatgpt-conversation.set-aside-" + strconv.Itoa(number) + ".json"
}

// SetAside moves whatever is at the record's name to the first free name beside
// it that is kept for this, and syncs the directory. The entry itself moves:
// it is not read, a link is not followed, and nothing is replaced or removed.
func (r *Repository) SetAside(ctx context.Context) repo.SavedConversationWrite {
	if ctx.Err() != nil {
		return repo.SavedConversationRefused
	}
	records, err := r.directory()
	if err != nil {
		return repo.SavedConversationRefused
	}
	defer records.file.Close()
	for number := 1; number <= asideNames; number++ {
		err = r.system.moveAside(records.descriptor(), name, asideName(number))
		switch {
		case errors.Is(err, unix.EEXIST):
			continue
		case err == nil || errors.Is(err, unix.ENOENT):
			return r.settle(records)
		}
		// The entry still at the name proves that nothing moved.
		var entry unix.Stat_t
		if unix.Fstatat(records.descriptor(), name, &entry, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return repo.SavedConversationUnproven
		}
		return repo.SavedConversationRefused
	}
	return repo.SavedConversationRefused
}
