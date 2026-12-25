package download

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

const (
	// A limit with no end given waits GitHub's own minimum; one that names a far
	// time is not waited for beyond an hour, its usual window.
	minLimitWait = 60_000
	maxLimitWait = 60 * 60_000
)

var (
	lengthForm = regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)
	waitForm   = regexp.MustCompile(`^[0-9]{1,9}$`)
	resetForm  = regexp.MustCompile(`^[0-9]{1,12}$`)
)

// Response is the head of an answer. Header names are in lower case; a header
// that was not sent is absent, not empty.
type Response struct {
	Status int
	Header map[string]string
}

// Redirected is whether the answer names another address.
func (r Response) Redirected() bool {
	return slices.Contains([]int{301, 302, 303, 307, 308}, r.Status)
}

// Framed refuses a body that is encoded, whose length is no plain number, or
// that announces more than limit bytes. nil admits it.
func (r Response) Framed(limit int64) *Failure {
	if encoding, sent := r.Header["content-encoding"]; sent && !strings.EqualFold(encoding, "identity") {
		return Refuse(selection.NetworkFailure, ReasonEncoding)
	}
	announced, sent := r.Header["content-length"]
	if !sent {
		return nil
	}
	if !lengthForm.MatchString(announced) {
		return Refuse(selection.NetworkFailure, ReasonLength)
	}
	if length, err := strconv.ParseInt(announced, 10, 64); err != nil || length > limit {
		return Refuse(selection.Oversize, ReasonLimit)
	}
	return nil
}

// Refused is what an answer other than 200 says about why. from is who was asked
// first, hosted that the asset host answered, now the time in milliseconds.
func (r Response) Refused(from selection.Source, hosted bool, now int64) *Failure {
	if r.Redirected() {
		return Refuse(selection.NetworkFailure, ReasonRedirect)
	}
	wait, waits := r.Header["retry-after"]
	spent := r.Header["x-ratelimit-remaining"] == "0"
	switch {
	// The asset host answers 403 for an expired address, not for a limit.
	case r.Status == 429, r.Status == 403 && (!hosted || waits || spent):
		failure := Refuse(selection.RateLimited, ReasonStatus)
		failure.RetryAt = retryAt(wait, spent, r.Header["x-ratelimit-reset"], now)
		return failure
	case r.Status == 404 && from != selection.SourcePage:
		return Refuse(selection.ReleaseWithdrawn, ReasonStatus)
	}
	return Refuse(selection.NetworkFailure, ReasonStatus)
}

func retryAt(wait string, spent bool, reset string, now int64) int64 {
	at := now
	if waitForm.MatchString(wait) {
		seconds, _ := strconv.ParseInt(wait, 10, 64)
		at = now + seconds*1000
	} else if spent && resetForm.MatchString(reset) {
		seconds, _ := strconv.ParseInt(reset, 10, 64)
		at = seconds * 1000
	}
	if at <= now {
		return now + minLimitWait
	}
	return min(at, now+maxLimitWait)
}
