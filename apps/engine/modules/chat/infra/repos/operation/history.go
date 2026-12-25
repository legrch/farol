package operation

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

var (
	errName    = errors.New("a file of the history does not name an attempt")
	errBound   = errors.New("the history is past its bounds")
	errChanged = errors.New("the history changed while it was read")
)

// History reads every attempt, in the order of the names, as
// apps/desktop/update/obligations.ts does, and judges it the same: a name that
// begins like an attempt's and is none, a file that cannot be read and a history
// past its bounds refuse all of it. An absent state directory holds nothing.
func (r *Repository) History(ctx context.Context) (operation.History, error) {
	var none operation.History
	if err := ctx.Err(); err != nil {
		return none, unreadable(err)
	}
	held, err := r.open(r.state, listed)
	if errors.Is(err, fs.ErrNotExist) {
		return none, nil
	}
	if err != nil {
		return none, unreadable(err)
	}
	defer held.close()
	names, err := held.names()
	if err != nil {
		return none, unreadable(err)
	}
	attempts, err := attemptsOf(names)
	if err != nil {
		return none, err
	}
	history := operation.History{Records: make([]operation.Record, 0, len(attempts))}
	for _, attempt := range attempts {
		if err := ctx.Err(); err != nil {
			return none, unreadable(err)
		}
		record, size, err := read(held, attempt)
		if err != nil {
			return none, err
		}
		if history.Bytes += size; history.Bytes > operation.HistoryBytes {
			return none, errors.Join(repo.ErrOperationCorrupt, errBound)
		}
		history.Records = append(history.Records, record)
	}
	if err := held.named(); err != nil {
		return none, unreadable(err)
	}
	return history, nil
}

// attemptsOf picks the attempts out of the names, sorted. A temporary file
// begins with a dot and is none.
func attemptsOf(names []string) ([]operation.Journal, error) {
	slices.Sort(names)
	var attempts []operation.Journal
	for _, name := range names {
		rest, found := strings.CutPrefix(name, attemptPrefix)
		if !found {
			continue
		}
		id, found := strings.CutSuffix(rest, attemptSuffix)
		if !found || !operation.Identifier(id) {
			return nil, errors.Join(repo.ErrOperationCorrupt, errName)
		}
		attempts = append(attempts, operation.Journal{Attempt: id})
	}
	if len(attempts) > operation.HistoryRecords {
		return nil, errors.Join(repo.ErrOperationCorrupt, errBound)
	}
	return attempts, nil
}

// read reads one attempt and refuses one that changed meanwhile.
func read(held folder, attempt operation.Journal) (operation.Record, int64, error) {
	var none operation.Record
	name := attemptPrefix + attempt.Attempt + attemptSuffix
	before, err := held.stat(name)
	if err != nil {
		return none, 0, unreadable(err)
	}
	data, err := held.read(name)
	if err != nil {
		return none, 0, unreadable(err)
	}
	record, err := decode(data)
	if err != nil {
		return none, 0, err
	}
	if !attempt.Holds(record.ID, record.Kind) {
		return none, 0, repo.ErrOperationCorrupt
	}
	after, err := held.stat(name)
	if err != nil || after != before {
		return none, 0, unreadable(errors.Join(errChanged, err))
	}
	return record, before.size, nil
}
