//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"golang.org/x/sys/unix"
)

// asideNames is how many records one directory can keep set aside.
const asideNames = 1000

// A file set aside is named by its number; until the owner was told of it, by
// its number and "untold".
const (
	asidePrefix = "chatgpt-conversation.set-aside-"
	untoldEnd   = ".untold.json"
)

func asideName(number int) string {
	return asidePrefix + strconv.Itoa(number) + ".json"
}

func untoldName(number int) string {
	return asidePrefix + strconv.Itoa(number) + untoldEnd
}

// SetAside moves whatever is at the record's name to the first free number
// beside it, under its untold name, and syncs the directory. The entry itself
// moves: it is not read, a link is not followed, and nothing is replaced or
// removed.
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
		// A number whose file was told of is taken too.
		var entry unix.Stat_t
		err = unix.Fstatat(records.descriptor(), asideName(number), &entry, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil {
			continue
		}
		if !errors.Is(err, unix.ENOENT) {
			return repo.SavedConversationRefused
		}
		err = r.system.moveAside(records.descriptor(), name, untoldName(number))
		switch {
		case errors.Is(err, unix.EEXIST):
			continue
		case err == nil || errors.Is(err, unix.ENOENT):
			return r.settle(records)
		}
		// The entry still at the name proves that nothing moved.
		if unix.Fstatat(records.descriptor(), name, &entry, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return repo.SavedConversationUnproven
		}
		return repo.SavedConversationRefused
	}
	return repo.SavedConversationRefused
}

// Untold reports whether a file that was set aside still has its untold name.
func (r *Repository) Untold(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	records, err := r.directory()
	if err != nil {
		return false, err
	}
	defer records.file.Close()
	numbers, err := untold(records)
	return len(numbers) > 0, err
}

// Told gives every file set aside its plain name: the owner was told.
func (r *Repository) Told(ctx context.Context) repo.SavedConversationWrite {
	if ctx.Err() != nil {
		return repo.SavedConversationRefused
	}
	records, err := r.directory()
	if err != nil {
		return repo.SavedConversationRefused
	}
	defer records.file.Close()
	numbers, err := untold(records)
	if err != nil {
		return repo.SavedConversationRefused
	}
	for index, number := range numbers {
		from := untoldName(number)
		if err := r.system.moveAside(records.descriptor(), from, asideName(number)); err != nil {
			var entry unix.Stat_t
			if index == 0 && unix.Fstatat(records.descriptor(), from, &entry, unix.AT_SYMLINK_NOFOLLOW) == nil {
				return repo.SavedConversationRefused
			}
			return repo.SavedConversationUnproven
		}
	}
	return r.settle(records)
}

// untold lists the numbers whose file has its untold name.
func untold(records directory) ([]int, error) {
	names, err := records.file.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	var numbers []int
	for _, name := range names {
		text, aside := strings.CutPrefix(name, asidePrefix)
		text, waiting := strings.CutSuffix(text, untoldEnd)
		if number, err := strconv.Atoi(text); aside && waiting && err == nil && name == untoldName(number) {
			numbers = append(numbers, number)
		}
	}
	return numbers, nil
}
