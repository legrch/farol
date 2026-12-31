package browser

import (
	"math"
	"unicode/utf8"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

func (a *Client) Observe(r browser.ObserveRequest) (*browser.ObserveResponse, error) {
	limit := r.Limit
	if limit == 0 {
		limit = browser.MaxObserveEvents
	}
	if !a.validBinding(r.Binding) || limit < 1 || limit > browser.MaxObserveEvents || r.AfterSequence == math.MaxUint64 {
		return nil, Invalid
	}
	raw, err := a.call(bridge.ObserveCommand{Binding: bindingFromPort(r.Binding), AfterSequence: r.AfterSequence, Limit: limit, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.ObservedReply)
	if !ok || len(reply.Events) > limit {
		return nil, Unsettled
	}
	// Validate semantic byte/ID bounds BEFORE allocating the port event slice.
	bytes := 0
	for _, e := range reply.Events {
		if len(e.Text) > browser.MaxObserveTextBytes || !utf8.ValidString(e.Text) || !validCode(e.Code) || (e.ProviderConversationID != "" && !opaque.Valid(e.ProviderConversationID)) || (e.UserTurnID != "" && !opaque.Valid(e.UserTurnID)) || (e.ReplyID != "" && !opaque.Valid(e.ReplyID)) || (e.SegmentID != "" && !opaque.Valid(e.SegmentID)) {
			return nil, Unsettled
		}
		bytes += len(e.ProviderConversationID) + len(e.Text) + len(e.Code) + len(e.UserTurnID) + len(e.ReplyID) + len(e.SegmentID)
		if bytes > browser.MaxObservePageBytes {
			return nil, Unsettled
		}
	}
	events := make([]browser.Observation, 0, len(reply.Events))
	for _, e := range reply.Events {
		events = append(events, browser.Observation{ProviderConversationID: e.ProviderConversationID, Binding: bindingToPort(e.Binding), Sequence: e.Sequence, ObservedAtMillis: e.ObservedAtMillis, Kind: browser.ObservationKind(e.Kind), Text: e.Text, Code: e.Code, UserTurnID: e.UserTurnID, ReplyID: e.ReplyID, SegmentID: e.SegmentID})
	}
	result := &browser.ObserveResponse{Events: events, Gap: reply.Gap}
	if err := browser.ValidateObserveResponse(r, result); err != nil {
		return nil, Unsettled
	}
	return result, nil
}
