package browse

import (
	"context"
	"errors"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	browsing "github.com/legrch/farol/apps/engine/modules/computer/domain/browse"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/pkg/envelope"
)

// codeUnavailable answers a root that refused without a code of its own.
const codeUnavailable = "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"

// refusal answers a call that did nothing the desktop does not know of: an earlier
// renewal in the same call was acknowledged. Any failure without a class stays an
// error: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	// Checked first: a classified cause must not make an unknown root known.
	var uncertain *publicationrules.Uncertain
	if errors.As(err, &uncertain) {
		return nil, err
	}
	var unread *service.Unread
	if errors.As(err, &unread) {
		code, _, _ := browsing.Disclosed(unread.Cause)
		return refused(code)
	}
	out, unclassified := envelope.Result(nil, err)
	var unclaimed *publicationrules.Refusal
	if unclassified != nil && errors.As(err, &unclaimed) {
		return refused(codeUnavailable)
	}
	return out, unclassified
}

func refused(code string) (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "refused", Code: code}, nil
}

// ended answers a call that ended before the root was asked. Whether the root is
// known was not asked either, so the outcome is not known.
func ended[Body any](*Body) error {
	return context.Canceled
}
