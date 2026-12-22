// Package settings is the desktop adapter of Computer settings: the delivery and
// mutation routes, the reciprocal storage exchange the delivery service writes
// through, and their wire mapping.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/transport/desktop"
)

var errExchange = errors.New("settings_store_exchange_unavailable")

// Exchange is one inherited-pipe reciprocal storage port. The
// existing host owns config.json mechanics; the Go service owns transitions.
// One outstanding call bounds its memory; settled calls retain nothing and
// their random command IDs are never reissued, so a repeated reply is refused.
// No reconnect, replacement store, disk reload or redelivery can settle an
// unknown call: the first one fences this exchange for its whole lifetime.
type Exchange struct {
	ctx   context.Context
	peer  wire.Context
	queue *exchange.Queue[json.RawMessage]
}

var _ delivery.Store = (*Exchange)(nil)

func NewExchange(ctx context.Context, peer wire.Context) (*Exchange, error) {
	if ctx == nil || ctx.Err() != nil || !desktop.ValidID(peer.ProfileId) || !desktop.ValidID(peer.BackendGeneration) {
		return nil, errExchange
	}
	queue, err := exchange.New[json.RawMessage](ctx, 1)
	if err != nil {
		return nil, errExchange
	}
	return &Exchange{ctx: ctx, peer: peer, queue: queue}, nil
}

func (s *Exchange) Load(ctx context.Context) (delivery.Snapshot, error) {
	raw, err := s.exchange(ctx, "read", nil)
	if err != nil {
		return delivery.Snapshot{}, err
	}
	var result wire.SettingsStoreReadResult
	if json.Unmarshal(raw, &result) != nil || result.Status != "ok" || result.Snapshot == nil {
		return delivery.Snapshot{}, errExchange
	}
	return snapshotFromWire(*result.Snapshot)
}

func (s *Exchange) CompareAndSet(ctx context.Context, change delivery.Change) (delivery.SaveResult, error) {
	raw, err := s.exchange(ctx, "replace", &change)
	if err != nil {
		return delivery.SaveResult{Publication: delivery.PublicationUnknown}, err
	}
	var result wire.SettingsStoreReplaceResult
	if json.Unmarshal(raw, &result) != nil {
		s.fence()
		return delivery.SaveResult{Publication: delivery.PublicationUnknown}, errExchange
	}
	switch result.Status {
	case "not_written":
		return delivery.SaveResult{Publication: delivery.NotWritten}, nil
	case "committed":
		if result.Snapshot != nil {
			snapshot, err := snapshotFromWire(*result.Snapshot)
			if err == nil {
				return delivery.SaveResult{Publication: delivery.Committed, Readback: &snapshot}, nil
			}
		}
	}
	s.fence()
	return delivery.SaveResult{Publication: delivery.PublicationUnknown}, nil
}

func (s *Exchange) fence() { s.queue.Fence() }

// advertised is the deadline as the peer is told it, in whole milliseconds, and
// the same instant for the call, which must not outlive it.
func advertised(until time.Time) (time.Time, string) {
	millis := until.UnixMilli()
	return time.UnixMilli(millis), strconv.FormatInt(millis, 10)
}

func (s *Exchange) exchange(ctx context.Context, kind string, change *delivery.Change) (answer json.RawMessage, err error) {
	if ctx == nil || ctx.Err() != nil || s.ctx.Err() != nil {
		return nil, errExchange
	}
	until := time.Now().Add(14 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(until) {
		until = d
	}
	until, deadline := advertised(until)
	var body any
	shape := ""
	switch kind {
	case "read":
		body, shape = wire.SettingsStoreRead{DeadlineMillis: deadline}, "SettingsStoreRead"
	case "replace":
		if change == nil || change.Expected.Current.ProfileID != s.peer.ProfileId {
			return nil, errExchange
		}
		body, shape = wire.SettingsStoreReplace{DeadlineMillis: deadline, Change: changeToWire(*change)}, "SettingsStoreReplace"
	default:
		return nil, errExchange
	}
	raw, err := json.Marshal(body)
	if err != nil || wire.Validate(shape, raw) != nil {
		return nil, errExchange
	}
	id, err := desktop.NewID()
	if err != nil {
		return nil, err
	}
	call, err := s.queue.Submit(ctx, until, exchange.Command{ID: id, Kind: kind, Body: raw})
	if err != nil {
		return nil, errExchange
	}
	// Removing the call and fencing are one step, so no other call can take
	// the slot of an unknown one.
	defer func() {
		if err != nil {
			call.Fence()
		} else {
			call.Release()
		}
	}()
	answer, err = call.Wait()
	if err == nil && (call.Err() != nil || s.ctx.Err() != nil) {
		return nil, errExchange
	}
	return answer, err
}

// Called only after delivery and effect owners freeze successfully. This proves
// transport quiescence only and never settles an unknown storage publication.
func (s *Exchange) QuiescePolling() error {
	if s.queue.Quiesce() != nil {
		return errExchange
	}
	return nil
}
