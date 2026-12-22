package settings

import (
	"context"
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

func (s *Exchange) next(ctx context.Context, deadline uint64) (*wire.SettingsStoreCommand, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, errExchange
	}
	until, err := exchange.Deadline(deadline)
	if err != nil {
		return nil, errExchange
	}
	command, err := s.queue.Next(ctx, until)
	if err != nil || command == nil {
		return nil, err
	}
	return &wire.SettingsStoreCommand{CommandId: command.ID, Kind: command.Kind, Body: command.Body}, nil
}

func (s *Exchange) complete(reply wire.SettingsStoreReply) error {
	// The queue consumes the call before any reply/body validation.
	err := s.queue.Complete(reply.CommandId, func(sent exchange.Command) (json.RawMessage, error) {
		if sent.Kind != reply.Kind || !validReply(reply.Kind, reply.Body, s.peer.ProfileId) {
			return nil, errExchange
		}
		return append(json.RawMessage(nil), reply.Body...), nil
	})
	if err == nil {
		return nil
	}
	if !errors.Is(err, exchange.ErrNotCurrent) {
		s.fence()
	}
	return errExchange
}

// discard spends the delivered command an unreadable reply names and fences the
// exchange, so that no later reply can settle it. It reports whether there was
// such a command.
func (s *Exchange) discard(id string) bool {
	err := s.queue.Complete(id, func(exchange.Command) (json.RawMessage, error) {
		return nil, errExchange
	})
	if errors.Is(err, exchange.ErrNotCurrent) {
		return false
	}
	s.fence()
	return true
}

func (s *Exchange) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.settings.store.next": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("SettingsStoreNext", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var body wire.SettingsStoreNext
			if json.Unmarshal(r.Body, &body) != nil {
				return desktop.InvalidRequest()
			}
			command, err := s.next(ctx, desktop.Uint(body.DeadlineMillis))
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "settings_store_exchange_unavailable"}, nil
			}
			raw, _ := json.Marshal(wire.SettingsStoreNextResult{Command: command})
			return &desktop.Outcome{Status: "ok", Data: raw}, nil
		}},
		// Not concurrent: the first reply to arrive spends its command, so a
		// corrected one behind it must not overtake.
		"computer.settings.store.reply": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if ctx.Err() != nil || r.OperationID == "" {
				return desktop.InvalidRequest()
			}
			refused := &desktop.Outcome{Status: "refused", Code: "settings_store_reply_refused"}
			var body wire.SettingsStoreReply
			if ipc.ValidateJSON(r.Body) != nil || wire.Validate("SettingsStoreReply", r.Body) != nil || json.Unmarshal(r.Body, &body) != nil || r.OperationID != body.CommandId {
				if s.discard(r.OperationID) {
					return refused, nil
				}
				return desktop.InvalidRequest()
			}
			if s.complete(body) != nil {
				return refused, nil
			}
			return &desktop.Outcome{Status: "ok", Data: json.RawMessage(`{}`)}, nil
		}},
	}
}

func validReply(kind string, raw json.RawMessage, profile string) bool {
	if ipc.ValidateJSON(raw) != nil {
		return false
	}
	var snapshot *wire.SettingsStoreSnapshot
	switch kind {
	case "read":
		var result wire.SettingsStoreReadResult
		if wire.Validate("SettingsStoreReadResult", raw) != nil || json.Unmarshal(raw, &result) != nil || (result.Status == "ok") != (result.Snapshot != nil) {
			return false
		}
		snapshot = result.Snapshot
	case "replace":
		var result wire.SettingsStoreReplaceResult
		if wire.Validate("SettingsStoreReplaceResult", raw) != nil || json.Unmarshal(raw, &result) != nil || (result.Status == "committed") != (result.Snapshot != nil) {
			return false
		}
		snapshot = result.Snapshot
	default:
		return false
	}
	if snapshot != nil {
		if snapshot.Current.ProfileId != profile || snapshot.Pending != nil && snapshot.Pending.ProfileId != profile {
			return false
		}
		if _, err := snapshotFromWire(*snapshot); err != nil {
			return false
		}
	}
	return true
}
