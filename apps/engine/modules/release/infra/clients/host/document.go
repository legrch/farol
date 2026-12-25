package host

import (
	"context"
	"io"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Read asks for a page or a manifest and holds it whole.
func (c *Client) Read(ctx context.Context, read selection.Read) selection.Answer {
	from := selection.SourceOf(read.URL)
	if read.Limit < 1 || read.Limit > from.Ceiling() || read.Redirected != (from == selection.SourceAsset) {
		return refused(download.Refuse(selection.NetworkFailure, download.ReasonAddress))
	}
	got, failure := c.open(ctx, read.URL, read.Limit, c.documentTime)
	if failure != nil {
		return refused(failure)
	}
	defer func() { _ = got.close() }()
	body, err := io.ReadAll(io.LimitReader(got.Body, read.Limit+1))
	switch {
	case int64(len(body)) > read.Limit:
		return refused(download.Refuse(selection.Oversize, download.ReasonLimit))
	case err != nil || ctx.Err() != nil:
		return refused(lost(ctx, int64(len(body))))
	}
	return selection.Answer{Body: body, FinalURL: got.final, Redirects: got.redirects}
}

func refused(failure *download.Failure) selection.Answer {
	return selection.Answer{Refusal: failure.Refusal, Reason: string(failure.Reason), RetryAt: failure.RetryAt}
}
