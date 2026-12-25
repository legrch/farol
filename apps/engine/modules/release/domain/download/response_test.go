package download

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestFramedReadsTheEncodingBeforeTheLength(t *testing.T) {
	for _, row := range []struct {
		header map[string]string
		want   Reason
	}{
		{nil, ""},
		{map[string]string{"content-encoding": "Identity", "content-length": "10"}, ""},
		{map[string]string{"content-length": "0"}, ""},
		{map[string]string{"content-encoding": "gzip", "content-length": "99"}, ReasonEncoding},
		{map[string]string{"content-encoding": ""}, ReasonEncoding},
		{map[string]string{"content-length": "01"}, ReasonLength},
		{map[string]string{"content-length": "-1"}, ReasonLength},
		{map[string]string{"content-length": "1.0"}, ReasonLength},
		{map[string]string{"content-length": ""}, ReasonLength},
		{map[string]string{"content-length": "1, 1"}, ReasonLength},
		{map[string]string{"content-length": "11"}, ReasonLimit},
		{map[string]string{"content-length": "99999999999999999999999"}, ReasonLimit},
	} {
		failure := Response{Status: 200, Header: row.header}.Framed(10)
		if (failure == nil) != (row.want == "") || failure != nil && failure.Reason != row.want {
			t.Errorf("%v = %v, want %q", row.header, failure, row.want)
		}
	}
}

func TestRefusedNamesTheLimitAndItsEnd(t *testing.T) {
	const now = 1_798_113_600_000
	for _, row := range []struct {
		status  int
		header  map[string]string
		from    selection.Source
		hosted  bool
		want    selection.Refusal
		retryAt int64
	}{
		{429, map[string]string{"retry-after": "90"}, selection.SourcePage, false, selection.RateLimited, now + 90_000},
		{403, map[string]string{"x-ratelimit-remaining": "0", "x-ratelimit-reset": "1798114200"}, selection.SourcePage, false, selection.RateLimited, now + 600_000},
		{403, nil, selection.SourcePage, false, selection.RateLimited, now + minLimitWait},
		{429, map[string]string{"retry-after": "86400"}, selection.SourcePage, false, selection.RateLimited, now + maxLimitWait},
		{429, map[string]string{"retry-after": "0"}, selection.SourcePage, false, selection.RateLimited, now + minLimitWait},
		{429, map[string]string{"retry-after": "Fri, 25 Dec 2026 12:00:00 GMT"}, selection.SourcePage, false, selection.RateLimited, now + minLimitWait},
		{403, map[string]string{"x-ratelimit-remaining": "0", "x-ratelimit-reset": "1"}, selection.SourcePage, false, selection.RateLimited, now + minLimitWait},
		{403, nil, selection.SourceAsset, true, selection.NetworkFailure, 0},
		{403, map[string]string{"retry-after": "x"}, selection.SourceAsset, true, selection.RateLimited, now + minLimitWait},
		{404, nil, selection.SourceAsset, false, selection.ReleaseWithdrawn, 0},
		{404, nil, selection.SourceAsset, true, selection.ReleaseWithdrawn, 0},
		{404, nil, selection.SourcePage, false, selection.NetworkFailure, 0},
		{302, map[string]string{"retry-after": "90"}, selection.SourcePage, false, selection.NetworkFailure, 0},
		{500, nil, selection.SourceAsset, false, selection.NetworkFailure, 0},
	} {
		got := Response{Status: row.status, Header: row.header}.Refused(row.from, row.hosted, now)
		if got.Refusal != row.want || got.RetryAt != row.retryAt || got.Unknown {
			t.Errorf("%d %v = %+v, want %s %d", row.status, row.header, got, row.want, row.retryAt)
		}
	}
}
