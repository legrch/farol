package host

import (
	"context"
	"io"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

var (
	_ client.ReleaseReader = (*Client)(nil)
	_ client.ArchiveSource = (*Client)(nil)
)

// Open asks for an archive of at most limit bytes. The bytes stay on the
// network until they are read.
func (c *Client) Open(ctx context.Context, url string, limit int64) (client.ArchiveBody, error) {
	if limit < 1 || limit > selection.MaxArchiveBytes || selection.SourceOf(url) != selection.SourceAsset {
		return nil, download.Refuse(selection.NetworkFailure, download.ReasonAddress)
	}
	body := &archive{ctx: ctx, client: c, started: c.now(), limit: limit}
	got, failure := c.open(ctx, url, limit, c.archiveTime)
	if failure != nil {
		if failure.Reason == download.ReasonNetwork && body.overran() {
			failure = timedOut()
		}
		return nil, failure
	}
	body.answer = got
	return body, nil
}

type archive struct {
	*answer
	ctx             context.Context
	client          *Client
	started         time.Time
	limit, received int64
}

// overran is measured from the first request, so a failure after that time is
// the time's and not the connection's.
func (a *archive) overran() bool { return a.client.now().Sub(a.started) >= a.client.archiveTime }

func timedOut() *download.Failure {
	return download.Refuse(selection.DownloadTimedOut, download.ReasonTimeout)
}

func (a *archive) Read(p []byte) (int, bool, error) {
	if a.ctx.Err() != nil {
		return 0, false, lost(a.ctx, a.received)
	}
	count, err := a.Body.Read(p)
	a.received += int64(count)
	switch {
	case a.received > a.limit:
		return 0, false, download.Refuse(selection.Oversize, download.ReasonLimit)
	case err == nil, err == io.EOF:
		return count, err == io.EOF, nil
	case a.ctx.Err() == nil && a.overran():
		return count, false, timedOut()
	}
	return count, false, lost(a.ctx, a.received)
}

func (a *archive) Close() error { return a.close() }
