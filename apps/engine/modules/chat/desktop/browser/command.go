package browser

import (
	"encoding/json"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

var (
	errCommandInvalid = errors.New("browser_command_invalid")
	errCommandBound   = errors.New("browser_command_bound")
)

func commandLease(command bridge.Command) (bridge.Lease, bool) {
	switch c := command.(type) {
	case bridge.PrepareCommand:
		return c.Lease, true
	case bridge.VerifySendCommand:
		return c.Binding.Lease, true
	case bridge.SendCommand:
		return c.Binding.Lease, true
	case bridge.ObserveCommand:
		return c.Binding.Lease, true
	case bridge.CancelCommand:
		return c.Binding.Lease, true
	case bridge.DisposeCommand:
		return c.Lease, true
	}
	return bridge.Lease{}, false
}

func encodeCommand(command bridge.Command) (string, json.RawMessage, uint64, error) {
	var kind, name string
	var value any
	var deadline uint64
	switch c := command.(type) {
	case bridge.PrepareCommand:
		kind, name, deadline = "prepare", "BrowserPrepare", c.DeadlineMillis
		value = wire.BrowserPrepare{Target: toTarget(c.Target), Lease: toLease(c.Lease), DeadlineMillis: strconv.FormatUint(deadline, 10)}
	case bridge.VerifySendCommand:
		kind, name, deadline = "verify-send", "BrowserVerifySend", c.DeadlineMillis
		value = wire.BrowserVerifySend{Required: toRequired(c.Required), Binding: toBinding(c.Binding), Requested: toSelection(c.Requested), PreviousUserTurnId: c.PreviousUserTurnID, PreviousReplyId: c.PreviousReplyID, IntentDigest: c.IntentDigest, DeadlineMillis: strconv.FormatUint(deadline, 10)}
	case bridge.SendCommand:
		kind, name, deadline = "send", "BrowserSend", c.DeadlineMillis
		value = wire.BrowserSend{Binding: toBinding(c.Binding), Verification: toVerification(c.Verification), IntentDigest: c.IntentDigest, Prompt: c.Prompt, DeadlineMillis: strconv.FormatUint(deadline, 10)}
	case bridge.ObserveCommand:
		if c.Limit < 1 || c.Limit > 128 {
			return "", nil, 0, errCommandInvalid
		}
		kind, name, deadline = "observe", "BrowserObserve", c.DeadlineMillis
		value = wire.BrowserObserve{Binding: toBinding(c.Binding), AfterSequence: strconv.FormatUint(c.AfterSequence, 10), Limit: uint32(c.Limit), DeadlineMillis: strconv.FormatUint(deadline, 10)}
	case bridge.CancelCommand:
		kind, name, deadline = "cancel", "BrowserCancel", c.DeadlineMillis
		value = wire.BrowserCancel{Binding: toBinding(c.Binding), DeadlineMillis: strconv.FormatUint(deadline, 10)}
	case bridge.DisposeCommand:
		kind, name, deadline = "dispose", "BrowserDispose", c.DeadlineMillis
		value = wire.BrowserDispose{Lease: toLease(c.Lease), DeadlineMillis: strconv.FormatUint(deadline, 10)}
	default:
		return "", nil, 0, errCommandInvalid
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return "", nil, 0, err
	}
	if err = wire.Validate(name, raw); err != nil {
		return "", nil, 0, err
	}
	if len(raw) > ipc.MaxFrameBytes/2 {
		return "", nil, 0, errCommandBound
	}
	return kind, raw, deadline, nil
}
