package journal

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"github.com/legrch/farol/pkg/limit"
	"os"
	"time"
)

type observation struct {
	view  *release.JournalView
	state *fileState
	data  []byte
}

func (r *Repo) Read(ctx context.Context) (*release.JournalView, error) {
	r.gate.Lock()
	defer r.gate.Unlock()
	if r.closed {
		return nil, release.JournalClosed
	}
	if ctx.Err() != nil {
		return nil, release.JournalCancelled
	}
	observed, err := r.read()
	if err != nil {
		return nil, err
	}
	return observed.view, nil
}

// read is descriptor-relative and called under the borrowed serialization gate.
// Reading an unknown write's physical bytes does not clear retained uncertainty.
func (r *Repo) read() (*observation, error) {
	return r.readWithOptions(readOptions{maxBytes: codec.MaxRecordBytes})
}

type readOptions struct {
	maxBytes int
	bound    func() error
}

func (o readOptions) check() error {
	if o.bound == nil {
		return nil
	}
	return o.bound()
}

func (r *Repo) readWithOptions(options readOptions) (observed *observation, result error) {
	// Registered before descriptor cleanup so the final bound includes Close.
	defer func() {
		if err := options.check(); err != nil {
			observed = nil
			result = errors.Join(result, err)
		}
	}()
	if err := options.check(); err != nil {
		return nil, err
	}
	if err := r.checkDirectory(); err != nil {
		return nil, err
	}
	if err := options.check(); err != nil {
		return nil, err
	}
	named, err := r.root.Lstat(filename)
	if errors.Is(err, os.ErrNotExist) {
		if r.checkpoint("read-absence") != nil {
			return nil, release.JournalChanged
		}
		if err := options.check(); err != nil {
			return nil, err
		}
		if r.checkDirectory() != nil {
			return nil, release.JournalChanged
		}
		if err := options.check(); err != nil {
			return nil, err
		}
		if _, err := r.root.Lstat(filename); !errors.Is(err, os.ErrNotExist) {
			return nil, release.JournalChanged
		}
		return &observation{view: &release.JournalView{Revision: r.revision(nil, nil)}}, nil
	}
	if err != nil {
		return nil, release.JournalUnavailable
	}
	if err := options.check(); err != nil {
		return nil, err
	}
	before, ok := metadata(named)
	if !ok || !privateFile(named, before) {
		return nil, codec.Invalid
	}
	if before.Size > int64(options.maxBytes) {
		return nil, codec.Oversized
	}
	if err := r.checkpoint("read-open"); err != nil {
		return nil, release.JournalChanged
	}
	if err := options.check(); err != nil {
		return nil, err
	}
	fd, err := r.root.OpenFile(filename, fileFlags(), 0)
	if err != nil {
		return nil, release.JournalChanged
	}
	closed := false
	defer func() {
		if !closed {
			fd.Close()
		}
	}()
	if err := options.check(); err != nil {
		return nil, err
	}
	opened, err := fd.Stat()
	if err != nil {
		return nil, release.JournalChanged
	}
	current, ok := metadata(opened)
	if !ok || !privateFile(opened, current) || current != before {
		return nil, release.JournalChanged
	}
	if err := options.check(); err != nil {
		return nil, err
	}
	data, err := limit.Read(fd, int64(options.maxBytes))
	if err != nil || int64(len(data)) != before.Size {
		return nil, release.JournalChanged
	}
	if err := options.check(); err != nil {
		return nil, err
	}
	if r.checkpoint("read-bytes") != nil {
		return nil, release.JournalChanged
	}
	if err := options.check(); err != nil {
		return nil, err
	}
	after, err := fd.Stat()
	if err != nil {
		return nil, release.JournalChanged
	}
	current, ok = metadata(after)
	if !ok || !privateFile(after, current) || current != before {
		return nil, release.JournalChanged
	}
	if err := options.check(); err != nil {
		return nil, err
	}
	again, err := r.root.Lstat(filename)
	if err != nil {
		return nil, release.JournalChanged
	}
	current, ok = metadata(again)
	if !ok || !privateFile(again, current) || current != before {
		return nil, release.JournalChanged
	}
	if err := options.check(); err != nil {
		return nil, err
	}
	if r.checkDirectory() != nil {
		return nil, release.JournalChanged
	}
	if err := options.check(); err != nil {
		return nil, err
	}
	if fd.Close() != nil {
		closed = true
		return nil, release.JournalChanged
	}
	closed = true
	if err := options.check(); err != nil {
		return nil, err
	}
	decoded, err := codec.DecodeJournal(data, record(release.Journal{Operation: r.operation}).Operation)
	if err != nil {
		return nil, err
	}
	value := decoded.Domain()
	return &observation{view: &release.JournalView{Value: &value, Revision: r.revision(&before, data)}, state: &before, data: data}, nil
}

var _ repo.HelperJournalRepository = (*Repo)(nil)

// ReadHelper observes physical bytes only; it grants no helper exit, startup or
// effect authority and never changes retained uncertainty or borrowed ownership.
func (r *Repo) ReadHelper(ctx context.Context) (*release.JournalView, error) {
	return r.readHelper(ctx, r.readWithOptions)
}

// query is a per-call test seam. Production always uses the shared native read.
func (r *Repo) readHelper(ctx context.Context, query func(readOptions) (*observation, error)) (view *release.JournalView, result error) {
	if ctx == nil {
		return nil, release.JournalInvalid
	}
	until, ok := ctx.Deadline()
	if !ok || until.IsZero() {
		return nil, release.JournalInvalid
	}
	bound := func() error {
		cause := ctx.Err()
		// Timer delivery can lag. Never renew or re-read the original deadline.
		if !time.Now().Before(until) {
			cause = errors.Join(cause, context.DeadlineExceeded)
		}
		if cause != nil {
			return errors.Join(release.JournalCancelled, cause)
		}
		return nil
	}
	r.gate.Lock()
	defer r.gate.Unlock()
	// A retained closed reader has no further influence over the operation,
	// including when a later context is cancelled before any read can enter.
	if r.closed {
		return nil, release.JournalClosed
	}
	// Wait for the query's actual synchronous return (including its cleanup),
	// then retain its failure alongside cancellation before releasing the gate.
	defer func() {
		if err := bound(); err != nil {
			view = nil
			result = errors.Join(result, err)
			if r.observation != nil {
				r.retainUnknown()
			}
		}
	}()
	if err := bound(); err != nil {
		return nil, err
	}
	if r.observation != nil {
		if r.unknown || r.observation.JournalUnknown(r.operation) {
			return nil, release.JournalUnknown
		}
		defer func() {
			if result != nil {
				r.retainUnknown()
			}
		}()
		if err := r.observation.ReverifyHelperJournalObservation(ctx, r.operation, r.identity()); err != nil {
			return nil, journalFailure(release.JournalUnproven, err)
		}
	}
	observed, err := query(readOptions{maxBytes: codec.MaxHelperRecordBytes, bound: bound})
	if err != nil {
		return nil, err
	}
	if r.observation != nil {
		if err := r.observation.ReverifyHelperJournalObservation(ctx, r.operation, r.identity()); err != nil {
			return nil, journalFailure(release.JournalUnproven, err)
		}
	}
	return observed.view, nil
}
