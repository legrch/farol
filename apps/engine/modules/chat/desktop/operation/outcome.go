package operation

import (
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/transport/desktop"
)

func done(data any) (*desktop.Outcome, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return &desktop.Outcome{Status: "ok", Data: body}, nil
}

// refusal is the closed answer to a call that was not done. The code is the
// failure's own; its kind says whether something may have been written. Any
// other failure stays an error, which the server reports as unknown.
func refusal(err error) (*desktop.Outcome, error) {
	var own *failure.Error
	if !errors.As(err, &own) {
		return nil, err
	}
	status := "refused"
	switch own.Kind() {
	case failure.Unavailable:
		status = "unavailable"
	case failure.Unknown:
		status = "unknown"
	}
	return &desktop.Outcome{Status: status, Code: own.Code()}, nil
}
