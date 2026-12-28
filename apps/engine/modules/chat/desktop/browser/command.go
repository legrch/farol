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

// Encode is the kind of a command and its JSON in the shape of that kind. What does
// not fit the shape, or is more than half a frame, is refused.
func Encode(command bridge.Command) (string, []byte, error) {
	var kind, name string
	var value any
	switch c := command.(type) {
	case bridge.PrepareCommand:
		kind, name = "prepare", "BrowserPrepare"
		value = wire.BrowserPrepare{Target: toTarget(c.Target), Lease: toLease(c.Lease), DeadlineMillis: strconv.FormatUint(c.DeadlineMillis, 10)}
	case bridge.VerifySendCommand:
		kind, name = "verify-send", "BrowserVerifySend"
		value = wire.BrowserVerifySend{Required: toRequired(c.Required), Binding: toBinding(c.Binding), Requested: toSelection(c.Requested), PreviousUserTurnId: c.PreviousUserTurnID, PreviousReplyId: c.PreviousReplyID, IntentDigest: c.IntentDigest, DeadlineMillis: strconv.FormatUint(c.DeadlineMillis, 10)}
	case bridge.SendCommand:
		kind, name = "send", "BrowserSend"
		value = wire.BrowserSend{Binding: toBinding(c.Binding), Verification: toVerification(c.Verification), IntentDigest: c.IntentDigest, Prompt: c.Prompt, DeadlineMillis: strconv.FormatUint(c.DeadlineMillis, 10)}
	case bridge.ObserveCommand:
		if c.Limit < 1 || c.Limit > 128 {
			return "", nil, errCommandInvalid
		}
		kind, name = "observe", "BrowserObserve"
		value = wire.BrowserObserve{Binding: toBinding(c.Binding), AfterSequence: strconv.FormatUint(c.AfterSequence, 10), Limit: uint32(c.Limit), DeadlineMillis: strconv.FormatUint(c.DeadlineMillis, 10)}
	case bridge.CancelCommand:
		kind, name = "cancel", "BrowserCancel"
		value = wire.BrowserCancel{Binding: toBinding(c.Binding), DeadlineMillis: strconv.FormatUint(c.DeadlineMillis, 10)}
	case bridge.DisposeCommand:
		kind, name = "dispose", "BrowserDispose"
		value = wire.BrowserDispose{Lease: toLease(c.Lease), DeadlineMillis: strconv.FormatUint(c.DeadlineMillis, 10)}
	default:
		return "", nil, errCommandInvalid
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return "", nil, err
	}
	if err = wire.Validate(name, raw); err != nil {
		return "", nil, err
	}
	if len(raw) > ipc.MaxFrameBytes/2 {
		return "", nil, errCommandBound
	}
	return kind, raw, nil
}
